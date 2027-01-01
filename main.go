//go:build windows

// Headroom shows what fills a Windows disk and frees the parts that are safe to free.
package main

import (
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	webview2 "github.com/jchv/go-webview2"
	"golang.org/x/sys/windows"
)

//go:embed ui/index.html
var page string

//go:embed ui/inter-latin.woff2
var interLatin []byte

//go:embed ui/inter-latin-ext.woff2
var interLatinExt []byte

// fullPage puts the fonts into the page, which may not load any files.
func fullPage() string {
	b := base64.StdEncoding.EncodeToString
	return strings.NewReplacer("{{latin}}", b(interLatin), "{{latin-ext}}", b(interLatinExt)).Replace(page)
}

type Item struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Tier     string   `json:"tier"`
	What     string   `json:"what"`
	After    string   `json:"after"`
	Size     int64    `json:"size"`
	Files    int64    `json:"files"`
	Paths    []string `json:"paths"`
	Blockers []string `json:"blockers"`
	Note     string   `json:"note"`
}

type Fixture struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

type Group struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

type Outcome struct {
	Name    string `json:"name"`
	Bytes   int64  `json:"bytes"`
	Skipped int64  `json:"skipped"`
	Error   string `json:"error"`
}

type Run struct {
	At       int64     `json:"at"`
	Drive    string    `json:"drive"`
	Freed    int64     `json:"freed"` // measured change in free space
	Removed  int64     `json:"removed"`
	Outcomes []Outcome `json:"outcomes"`
}

type App struct {
	mu       sync.Mutex
	phase    string // idle | scanning | measuring | ready | cleaning
	drive    string
	scan     *Scan
	items    []Item
	fixtures []Fixture
	groups   []Group
	last     *Run
	version  int
	working  string
	done     atomic.Int64
	goal     int64
	projects int64
	ai       *AI
	linux    Linux
	speed    Speed
	hwnd     uintptr
}

func (a *App) busy() bool {
	return a.phase == "scanning" || a.phase == "measuring" || a.phase == "cleaning"
}

// say names what is being worked on, for the page to show.
func (a *App) say(s string) { a.mu.Lock(); a.working = s; a.mu.Unlock() }

func (a *App) startScan(drive string) error {
	ok := false
	for _, d := range fixedDrives() {
		ok = ok || d == drive
	}
	if !ok {
		return errors.New("That drive isn’t available")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.busy() {
		return errors.New("Already working")
	}
	if a.ai != nil {
		a.ai.dropAdvice("windows")
	}
	a.phase, a.drive, a.scan = "scanning", drive, NewScan(drive)
	go func(s *Scan) {
		s.Run()
		if s.stop.Load() {
			a.mu.Lock()
			a.scan, a.items, a.last, a.phase = nil, nil, nil, "idle"
			a.mu.Unlock()
			return
		}
		for i, x := range s.Artifacts {
			x.ID = "p" + itoa(i)
		}
		a.mu.Lock()
		a.phase = "measuring"
		a.fixtures, a.groups = describe(s)
		a.mu.Unlock()
		items := measure(s, nil, a.say)
		_ = keep(s.Drive, s.snapshot(s.owners())) // without it, only the comparison is missing
		a.mu.Lock()
		a.items, a.phase, a.working = items, "ready", ""
		a.version++
		a.mu.Unlock()
	}(a.scan)
	return nil
}

func itoa(i int) string { b, _ := json.Marshal(i); return string(b) }

// measure sizes each rule. The scan already knows whole folders, so only
// age-limited rules and ones just cleaned (fresh) are walked again.
func measure(s *Scan, fresh map[string]bool, say func(string)) []Item {
	rs := rulesOn(s.Drive)
	out := make([]Item, len(rs))
	live := running()
	var wg sync.WaitGroup
	sem := make(chan struct{}, runtime.NumCPU())
	for i, r := range rs {
		wg.Add(1)
		go func(i int, r Rule) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if len(r.targets()) > 0 {
				say(r.Name)
			}
			t, err := r.preview(s, fresh[r.ID])
			out[i] = Item{ID: r.ID, Name: r.Name, Tier: r.Tier, What: r.What, After: r.After, Size: t.Bytes, Files: t.Files, Paths: r.targets(), Blockers: blockers(r, live)}
			if err != nil {
				out[i].Note = err.Error()
			}
		}(i, r)
	}
	wg.Wait()
	if size, n := recycleBin(s.Drive); n > 0 {
		out = append(out, Item{ID: "bin", Name: "Recycle Bin", Tier: "choice", What: "Files you deleted earlier.", After: "They can no longer be restored.", Size: size, Files: n, Paths: []string{}})
	}
	kept := []Item{}
	for _, i := range out {
		if i.Size > 1<<20 || i.Note != "" {
			kept = append(kept, i)
		}
	}
	return kept
}

func describe(s *Scan) ([]Fixture, []Group) {
	fx := []Fixture{}
	add := func(id, p string, n int64) {
		if n > 500<<20 {
			fx = append(fx, Fixture{id, p, n})
		}
	}
	for _, f := range s.Big {
		low := strings.ToLower(f.Path)
		if strings.HasSuffix(low, ".vhdx") {
			if strings.Contains(low, `\docker\`) {
				add("docker", f.Path, f.Size)
			} else if strings.HasSuffix(low, `\ext4.vhdx`) {
				add("wsl", f.Path, f.Size)
			}
		}
	}
	add("avd", filepath.Join(home(), ".android", "avd"), s.sizeOf(filepath.Join(home(), ".android", "avd")))
	var sys int64
	if s.Drive == systemDrive() {
		h, p := fileSize("hiberfil.sys"), fileSize("pagefile.sys")
		sys = h + p
		add("hiber", s.Drive+"hiberfil.sys", h)
		add("page", s.Drive+"pagefile.sys", p)
		add("winsxs", s.Drive+`Windows\WinSxS`, s.sizeOf(s.Drive+`Windows\WinSxS`))
		add("installer", s.Drive+`Windows\Installer`, s.sizeOf(s.Drive+`Windows\Installer`))
	}
	win := s.sizeOf(s.Drive + "Windows")
	prog := s.sizeOf(s.Drive+"Program Files") + s.sizeOf(s.Drive+"Program Files (x86)") + s.sizeOf(s.Drive+"ProgramData")
	appdata := s.sizeOf(filepath.Join(home(), "AppData"))
	users := s.sizeOf(s.Drive+"Users") - appdata
	g := []Group{{"Windows", win}, {"Memory files", sys}, {"Programs", prog}, {"App data", appdata}, {"Personal folders", users}}
	return fx, g
}

func (a *App) startClean(ids []string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.phase != "ready" {
		return errors.New("Scan the disk first")
	}
	want := map[string]bool{}
	for _, i := range ids {
		want[i] = true
	}
	var goal int64
	for _, i := range a.items {
		if want[i.ID] {
			goal += i.Size
		}
	}
	var arts []*Artifact
	for _, x := range a.scan.Artifacts {
		if want[x.ID] {
			arts = append(arts, x)
			goal += x.Size
		}
	}
	if goal == 0 {
		return errors.New("Nothing is selected")
	}
	a.phase, a.goal = "cleaning", goal
	a.done.Store(0)
	drive := a.drive
	go func() {
		before, _ := diskSpace(drive)
		run := &Run{At: now(), Drive: drive, Outcomes: []Outcome{}}
		tick := func(n int64) { a.done.Add(n) }
		note := func(name string, t Tally, err error) {
			o := Outcome{Name: name, Bytes: t.Bytes, Skipped: t.Skipped}
			if err != nil {
				o.Error = err.Error()
			}
			run.Removed += t.Bytes
			run.Outcomes = append(run.Outcomes, o)
		}
		for _, r := range rulesOn(drive) {
			if !want[r.ID] {
				continue
			}
			a.say(r.Name)
			if b := blockers(r, running()); len(b) > 0 {
				note(r.Name, Tally{}, errors.New("Still open: "+strings.Join(b, ", ")+". Close it and try again"))
				continue
			}
			t, err := r.run(false, tick)
			note(r.Name, t, err)
		}
		if want["bin"] {
			a.say("Recycle Bin")
			size, _ := recycleBin(drive)
			err := emptyBin(drive)
			if err != nil {
				size = 0
			}
			note("Recycle Bin", Tally{Bytes: size}, err)
		}
		for _, x := range arts {
			a.say(x.Path)
			t, err := x.remove(tick)
			note(x.Path, t, err)
		}
		after, _ := diskSpace(drive)
		if run.Freed = after - before; run.Freed < 0 {
			run.Freed = 0
		}
		record(run)
		a.say("")
		items := measure(a.scan, want, func(string) {})
		a.mu.Lock()
		left := a.scan.Artifacts[:0:0]
		for _, x := range a.scan.Artifacts {
			if _, err := os.Lstat(x.Path); err == nil {
				left = append(left, x)
			}
		}
		a.scan.Artifacts = left
		a.items, a.last, a.phase = items, run, "ready"
		a.version++
		a.mu.Unlock()
	}()
	return nil
}

func dataDir() string {
	d := filepath.Join(local(), "Headroom")
	_ = os.MkdirAll(d, 0o755)
	return d
}

func record(r *Run) {
	f, err := os.OpenFile(filepath.Join(dataDir(), "history.jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(r)
	_, _ = f.Write(append(b, '\n'))
}

func history() []Run {
	out := []Run{}
	b, _ := os.ReadFile(filepath.Join(dataDir(), "history.jsonl"))
	for _, l := range strings.Split(string(b), "\n") {
		var r Run
		if l != "" && json.Unmarshal([]byte(l), &r) == nil {
			out = append([]Run{r}, out...)
		}
	}
	return out
}

// cleanable splits a folder's size by cleanup group. The caller holds a.mu.
func (a *App) cleanable(folder string, size int64) map[string]int64 {
	out := map[string]int64{}
	low := strings.ToLower(folder)
	add := func(tier, target string, n int64) {
		t := strings.ToLower(target)
		if low == t || strings.HasPrefix(low, t+`\`) {
			out[tier] += min(n, size) // inside something cleanable
		} else if strings.HasPrefix(t, low+`\`) {
			out[tier] += n
		}
	}
	for _, i := range a.items {
		for _, p := range i.Paths {
			add(i.Tier, p, min(a.scan.sizeOf(p), i.Size))
		}
	}
	for _, x := range a.scan.Artifacts {
		add("project", x.Path, x.Size)
	}
	return out
}

func (a *App) explore(path string) (any, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.phase != "ready" {
		return nil, errors.New("Scan the disk first")
	}
	n := a.scan.find(path)
	if n == nil {
		return nil, errors.New("That folder wasn’t in the last scan")
	}
	type kid struct {
		Name  string `json:"name"`
		Size  int64  `json:"size"`
		Files int64  `json:"files"`
		// Clean is how much of this folder each group could free.
		Clean map[string]int64 `json:"clean"`
	}
	kids := []kid{}
	for i, k := range n.Kids {
		if i == 60 {
			break
		}
		kids = append(kids, kid{k.Name, k.Size, k.Files, a.cleanable(filepath.Join(path, k.Name), k.Size)})
	}
	big := a.scan.Big
	if len(big) > 60 {
		big = big[:60]
	}
	return map[string]any{"path": path, "size": n.Size, "own": n.Own, "kids": kids, "big": big}, nil
}

// call is the only door between the page and Windows. The page sends ids of
// things already found by a scan, never paths to delete.
func (a *App) call(method, arg string) (any, error) {
	switch method {
	case "status":
		a.mu.Lock()
		defer a.mu.Unlock()
		free, total := diskSpace(a.drive)
		out := map[string]any{"phase": a.phase, "drive": a.drive, "system": systemDrive(), "free": free, "total": total, "version": a.version, "working": a.working, "done": a.done.Load(), "goal": a.goal, "open": takeOpen()}
		if a.scan != nil {
			out["files"], out["bytes"], out["projects"] = a.scan.files.Load(), a.scan.bytes.Load(), a.scan.projects.Load()
			a.scan.mu.Lock()
			out["largest"] = a.scan.largest
			a.scan.mu.Unlock()
		}
		return out, nil
	case "result":
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.scan == nil || a.busy() {
			return nil, errors.New("Not ready")
		}
		arts := a.scan.Artifacts
		if arts == nil {
			arts = []*Artifact{}
		}
		return map[string]any{"items": a.items, "projects": arts, "fixtures": a.fixtures, "groups": a.groups, "last": a.last,
			"seconds": a.scan.Seconds, "denied": a.scan.Denied, "scanned": a.scan.Root.Size}, nil
	case "wake": // the page is waiting; see the end of ui/index.html
		return nil, nil
	case "drives":
		return fixedDrives(), nil
	case "scan":
		return nil, a.startScan(arg)
	case "stop":
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.phase == "scanning" {
			a.scan.stop.Store(true)
		}
		return nil, nil
	case "clean":
		var ids []string
		if err := json.Unmarshal([]byte(arg), &ids); err != nil {
			return nil, err
		}
		return nil, a.startClean(ids)
	case "explore":
		return a.explore(arg)
	case "growth":
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.growth(arg)
	case "forgetScans":
		return nil, forgetScans()
	case "ai":
		return a.ai.state(), nil
	case "aiSet":
		return nil, a.ai.configure(arg)
	case "aiKey":
		return nil, a.ai.setKey(arg)
	case "aiForget":
		return nil, a.ai.forget()
	case "aiPreview":
		return a.describeFolder(arg)
	case "aiExplain":
		sent, err := a.describeFolder(arg)
		if err != nil {
			return nil, err
		}
		return nil, a.ai.explain(arg, sent)
	case "aiAdvicePreview":
		sent, _, err := a.adviceList(arg)
		return sent, err
	case "aiAdvice":
		sent, es, err := a.adviceList(arg)
		if err != nil {
			return nil, err
		}
		return nil, a.ai.advise(arg, sent, es)
	case "theme":
		titleBar(a.hwnd, arg == "dark")
		return nil, nil
	case "system":
		return systemInfo(), nil
	case "speed":
		if arg == "look" {
			a.speed.look()
		}
		return a.speed.state(), nil
	case "serviceLater":
		return nil, a.speed.change(arg, false)
	case "serviceBack":
		return nil, a.speed.change(arg, true)
	case "history":
		return history(), nil
	case "restartPending":
		return restartPending(), nil
	case "task":
		return nil, userTask(arg)
	case "admin":
		return nil, adminTask(arg)
	case "open":
		if l, ok := links[arg]; ok {
			return nil, shellOpen("open", l, "")
		}
		return nil, errors.New("unknown link")
	case "reveal":
		return nil, reveal(arg)
	}
	if strings.HasPrefix(method, "watch") {
		return watchCall(method, arg)
	}
	if strings.HasPrefix(method, "linux") || method == "dockerShrink" {
		if method == "linuxLook" {
			a.ai.dropAdvice("linux")
		}
		return a.linux.call(method, arg)
	}
	return nil, errors.New("unknown request")
}

// fit returns a length that, centred on a screen, stays between lo and hi:
// the part of the screen the taskbar leaves free. A window that is too tall
// would otherwise start above the screen, on a monitor placed there.
func fit(want, screen, lo, hi int) uint {
	if room := screen - 2*max(lo, screen-hi); hi > lo && room > 0 {
		want = min(want, room)
	}
	return uint(want)
}

func windowSize(scale float64) (uint, uint) {
	var free struct{ left, top, right, bottom int32 }
	user32.NewProc("SystemParametersInfoW").Call(0x30, 0, uintptr(unsafe.Pointer(&free)), 0) // SPI_GETWORKAREA, main screen
	sw, _, _ := pMetric.Call(0)
	sh, _, _ := pMetric.Call(1)
	return fit(int(1240*scale), int(sw), int(free.left), int(free.right)), fit(int(830*scale), int(sh), int(free.top), int(free.bottom))
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "--watch" {
		watch()
		return
	}
	runtime.LockOSThread()
	scale := 1.0
	if p := user32.NewProc("SetProcessDpiAwarenessContext"); p.Find() == nil {
		p.Call(^uintptr(3)) // per-monitor v2
	}
	if p := user32.NewProc("GetDpiForSystem"); p.Find() == nil {
		if d, _, _ := p.Call(); d > 0 {
			scale = float64(d) / 96
		}
	}
	width, height := windowSize(scale)
	w := webview2.NewWithOptions(webview2.WebViewOptions{
		DataPath:      filepath.Join(dataDir(), "webview"),
		AutoFocus:     true,
		WindowOptions: webview2.WindowOptions{Title: "Headroom", Width: width, Height: height, IconId: 1, Center: true},
	})
	if w == nil {
		t, _ := windows.UTF16PtrFromString("Headroom needs the Microsoft Edge WebView2 Runtime, which comes with Windows 11. Install it from Microsoft, then open Headroom again.")
		c, _ := windows.UTF16PtrFromString("Headroom")
		user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(t)), uintptr(unsafe.Pointer(c)), 0x30)
		return
	}
	defer w.Destroy()
	app := &App{phase: "idle", drive: systemDrive(), ai: newAI(), hwnd: uintptr(w.Window())}
	if err := w.Bind("native", app.call); err != nil {
		panic(err)
	}
	resumeWatch()
	w.SetHtml(fullPage())
	w.Run()
	watchOnClose()
}
