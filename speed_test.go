//go:build windows

package main

import (
	"encoding/binary"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCommandExe(t *testing.T) {
	win := os.Getenv("SystemRoot")
	for in, want := range map[string]string{
		`"C:\Program Files\App\App.exe" --hidden`:       `C:\Program Files\App\App.exe`,
		`C:\Program Files\App\App.exe /start`:           `C:\Program Files\App\App.exe`,
		`C:\my.exe.files\App.exe -x`:                    `C:\my.exe.files\App.exe`,
		`%SystemRoot%\system32\svchost.exe -k netsvcs`:  win + `\system32\svchost.exe`,
		`\SystemRoot\System32\DriverStore\x\driver.exe`: win + `\System32\DriverStore\x\driver.exe`,
		``: ``,
	} {
		if got := commandExe(in); !strings.EqualFold(got, want) {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}

func TestLinkTarget(t *testing.T) {
	link := func(flags uint32, path string) []byte {
		b := make([]byte, 0x4C)
		b[0] = 0x4C
		binary.LittleEndian.PutUint32(b[0x14:], flags)
		b = append(b, 4, 0, 1, 2, 3, 4) // item ids
		info := make([]byte, 0x1C)
		for at, v := range map[int]uint32{0: uint32(0x1C + len(path) + 1), 4: 0x1C, 8: 1, 16: 0x1C} {
			binary.LittleEndian.PutUint32(info[at:], v)
		}
		return append(append(append(b, info...), path...), 0)
	}
	if got := linkTarget(link(3, `C:\App\App.exe`)); got != `C:\App\App.exe` {
		t.Error(got)
	}
	for _, bad := range [][]byte{nil, {0x4C, 0, 0, 0}, link(1, `C:\x.exe`), link(3, "C:\\\xe9.exe"), link(3, "x")[:0x60]} {
		if got := linkTarget(bad); got != "" {
			t.Errorf("made up a target: %q", got)
		}
	}
}

func TestMemoryIsCountedOnce(t *testing.T) {
	ps := []proc{
		{pid: 1, path: `c:\apps\steam\steam.exe`, mem: 1},
		{pid: 2, path: `c:\apps\steam\bin\helper.exe`, mem: 2},
		{pid: 3, path: `c:\apps\steam\steamapps\common\game\game.exe`, mem: 4},
		{pid: 4, path: `c:\apps\steam\service.exe`, mem: 8},
		{pid: 5, path: `c:\edge\msedgewebview2.exe`, name: "msedgewebview2.exe", parent: 1, mem: 16},
		{pid: 6, path: `c:\edge\msedgewebview2.exe`, name: "msedgewebview2.exe", parent: 99, mem: 32},
		{pid: 7, path: `c:\apps\steamy\other.exe`, mem: 64},
	}
	programs := []Starter{{folder: `c:\apps\steam`}, {folder: `c:\apps`}, {folder: ""}}
	services := []Starter{{pid: 4}, {pid: 4}, {}}
	addMemory(programs, services, ps)
	if programs[0].Size != 19 || !programs[0].Running || programs[1].Size != 64 || // a game is not part of the launcher
		programs[2].Running {
		t.Errorf("%+v", programs)
	}
	if services[0].Size != 8 || services[1].Size != 0 || services[2].Size != 0 {
		t.Errorf("%+v", services)
	}
}

func TestSomeServicesAreNeverChanged(t *testing.T) {
	win := os.Getenv("SystemRoot")
	if !partOfWindows(win+`\System32\svchost.exe`, "Microsoft Corporation") || !partOfWindows("", "") || !partOfWindows(win+`\x.exe`, "") {
		t.Error("a Windows service could be changed")
	}
	if partOfWindows(`C:\Program Files\App\a.exe`, "App") {
		t.Error("an app counted as Windows")
	}
	for _, c := range []struct {
		s         Starter
		protected bool
		fixed     bool
	}{
		{Starter{Name: "x", Path: `C:\a\b.exe`, Maker: "Example"}, false, false},
		{Starter{Name: "x", Path: `C:\a\b.exe`, Maker: "Example"}, true, true},
		{Starter{Name: "x", Path: `C:\a\b.exe`, Maker: "ESET, spol. s r.o."}, false, true},
		{Starter{Name: "x", Path: win + `\System32\b.exe`, Maker: "Example"}, false, true},
		{Starter{Name: "example-threatprotection-service", Path: `C:\a\b.exe`, Maker: "Example"}, false, true},
		{Starter{Name: "x", Path: win + `\System32\DriverStore\n.exe`, Maker: "Example"}, false, true},
		{Starter{Name: "Microsoft Defender Antivirus Service", Path: `C:\ProgramData\a.exe`, Maker: "Microsoft"}, false, true},
	} {
		if (leaveOn(c.s, c.protected) != "") != c.fixed {
			t.Errorf("%+v", c)
		}
	}
	t.Setenv("USERPROFILE", tmp(t))
	var s Speed
	for _, id := range []string{"", "svc:", "app:user:x", `svc:x" start= disabled`, "svc:no such service", "svc:EventLog"} {
		if s.change(id, false) == nil || s.change(id, true) == nil {
			t.Errorf("%q was accepted", id)
		}
	}
	if len(savedStarts()) != 0 {
		t.Error("a refused change was remembered")
	}
}

// Reads the real PC, and only reads.
func TestSpeedLooksAtThisPC(t *testing.T) {
	t.Setenv("USERPROFILE", tmp(t))
	var s Speed
	s.look()
	for n := 0; ; n++ {
		s.mu.Lock()
		done := !s.busy
		s.mu.Unlock()
		if done {
			break
		}
		if n > 600 {
			t.Fatal("took too long")
		}
		time.Sleep(50 * time.Millisecond)
	}
	i := s.info
	if len(i.Windows) < 10 || i.MemTotal == 0 || i.Total == 0 || i.Uptime == 0 {
		t.Fatalf("%+v", i)
	}
	var me int64
	exe, _ := os.Executable()
	for _, p := range processes() {
		if p.pid == uint32(os.Getpid()) {
			me = p.mem
			if !strings.EqualFold(filepath.Base(p.path), filepath.Base(exe)) {
				t.Error("wrong path", p.path)
			}
		}
	}
	if me < 1<<20 {
		t.Error("own memory not found:", me)
	}
	for _, x := range i.Services {
		t.Logf("%s | %s | %s | %d MB", x.Name, x.Maker, x.Fixed, x.Size>>20)
	}
	for _, x := range i.Programs {
		if strings.Contains(x.Name, "ms-resource") {
			t.Error("no readable name:", x.Name)
		}
		t.Logf("%s | %s | on %v | %d MB", x.Name, x.Maker, x.On, x.Size>>20)
	}
}

func TestSpeedAdvice(t *testing.T) {
	answer := `{"summary":"Fine.","steps":[{"n":1,"verdict":"clear","why":"A."},{"n":2,"verdict":"check","why":"B."},{"n":9,"verdict":"clear","why":"C."}]}`
	ai := testAI(t, func(w http.ResponseWriter, r *http.Request) { reply(w, 200, message("end_turn", answer)) })
	_ = writeSecret(ai.target, fakeKey)
	_ = ai.configure(`{"on":true}`)
	a := &App{ai: ai}
	if _, err := a.call("aiAdvice", "speed"); err == nil {
		t.Fatal("advised before looking")
	}
	a.speed.info = &SpeedInfo{Programs: []Starter{{ID: "app:a", Name: "A", On: true, Size: 5 << 20, Path: `C:\secret\a.exe`}, {ID: "app:off", Name: "Off"}},
		Services: []Starter{{ID: "svc:d", Name: "Driver", On: true, Fixed: "x"}, {ID: "svc:b", Name: "B", On: true}}}
	sent, _ := a.call("aiAdvicePreview", "speed")
	if s := sent.(string); strings.Contains(s, "secret") || strings.Contains(s, "Driver") || strings.Contains(s, "Off") || !strings.Contains(s, "2. B") {
		t.Fatal(s)
	}
	for _, want := range []int{2, 0} { // no suggestions is an answer too
		if _, err := a.call("aiAdvice", "speed"); err != nil {
			t.Fatal(err)
		}
		if j := wait(t, ai); j.State != "done" || len(j.Advice.Steps) != want {
			t.Fatalf("%+v", j)
		}
		answer = `{"summary":"Nothing to change.","steps":[]}`
	}
}
