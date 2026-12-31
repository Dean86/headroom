//go:build windows

package main

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestTellingFolders(t *testing.T) {
	g := int64(1) << 30
	dirs := []LinuxFile{{Path: "/h", Size: 20 * g}, {Path: "/h/a", Size: 15 * g}, {Path: "/h/a/target", Size: 14 * g}, {Path: "/h/b", Size: 4 * g}, {Path: "/h/b/c", Size: 4 * g}}
	got := telling(dirs, []LinuxItem{{Path: "/h/a/target", Size: 14 * g}})
	if len(got) != 2 || got[0].Path != "/h/b/c" || got[1].Path != "/h/a" || got[1].Size != g {
		t.Fatalf("%+v", got)
	}
}

func TestShellQuote(t *testing.T) {
	if got := shellQuote(`a'b $(x)`); got != `'a'\''b $(x)'` {
		t.Fatal(got)
	}
	if runScript(context.Background(), "x", []string{"a\nb"}, nil) == nil {
		t.Fatal("accepted a line break")
	}
}

func TestLinuxCleanTakesOnlyWhatTheScanFound(t *testing.T) {
	x := &Linux{}
	if x.startClean([]string{"npm"}) == nil {
		t.Fatal("cleaned without a scan")
	}
	x.look = &Look{Name: "none", Items: []LinuxItem{{ID: "npm"}}}
	if x.startClean([]string{"project:/home/me", "yarn"}) == nil {
		t.Fatal("accepted something the scan never found")
	}
	if x.startShrink("no such linux", false) == nil || x.startLook("no such linux") == nil {
		t.Fatal("accepted an unknown distribution")
	}
}

func TestLinuxPrefsAreRemembered(t *testing.T) {
	t.Setenv("USERPROFILE", tmp(t))
	if p := readLinuxPrefs(); p.Skip || p.Name != "" {
		t.Fatalf("the scan should look inside Linux at first: %+v", p)
	}
	x := &Linux{}
	if _, err := x.call("linuxSet", `{"skip":true,"name":"Debian"}`); err != nil {
		t.Fatal(err)
	}
	if p := readLinuxPrefs(); !p.Skip || p.Name != "Debian" {
		t.Fatalf("%+v", p)
	}
	if _, err := x.call("linuxSet", "nonsense"); err == nil || !readLinuxPrefs().Skip {
		t.Fatal("a broken setting was saved")
	}
}

// The whole path on a throwaway distribution. HEADROOM_TEST_DISTRO names one
// made for this; its files are deleted and it is stopped.
func TestRealLinux(t *testing.T) {
	name := os.Getenv("HEADROOM_TEST_DISTRO")
	if !strings.HasPrefix(name, "headroom-test") {
		t.Skip("needs a throwaway distribution")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	sh := func(s string) string {
		out, err := wsl(ctx, "-d", name, "--cd", "/", "--exec", "/bin/sh", "-c", s).Output() // stderr has WSL's own start-up warnings
		if err != nil {
			t.Fatalf("%s: %v %s", s, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	sh(`mkdir -p /root/.npm/_cacache /root/keep; dd if=/dev/urandom of=/root/.npm/_cacache/big bs=1M count=300 2>/dev/null; dd if=/dev/urandom of=/root/keep/data bs=1M count=40 2>/dev/null; sync`)
	const sums = "find /root/keep /bin /etc/passwd -type f -exec sha256sum {} + | sort"
	want := sh(sums)
	l, err := lookInside(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Items) != 1 || l.Items[0].ID != "npm" || l.Items[0].Size < 300<<20 {
		t.Fatalf("%+v", l)
	}
	d, err := distro(name, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := compact(d.File, 0, nil); err != errDiskInUse {
		t.Fatal("a running Linux must be refused, got", err)
	}
	var freed int64
	if err := runScript(ctx, name, []string{"clean", "npm"}, func(f []string) {
		if f[0] == "cleaned" {
			freed = number(f[2]) << 10
		}
	}); err != nil || freed < 290<<20 {
		t.Fatal(err, freed)
	}
	// Windows releases the disk only when all of WSL stops, which would end other
	// work on this PC. So this compacts a copy and starts Linux from that.
	if err := trim(ctx, name); err != nil {
		t.Fatal(err)
	}
	if out, err := wsl(ctx, "--terminate", name).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	copied := filepath.Join(tmp(t), "copy.vhdx") // WSL wants a folder of its own
	if err := copyShared(d.File, copied); err != nil {
		t.Fatal(err)
	}
	size := func() int64 { i, _ := os.Stat(copied); return i.Size() }
	before, start := size(), time.Now()
	if err := compact(copied, 0, func(n int) { t.Log(n, "%", time.Since(start).Round(time.Millisecond)) }); err != nil {
		t.Fatal(err)
	}
	t.Logf("disk file %d MB -> %d MB, elevated: %v", before>>20, size()>>20, windows.GetCurrentProcessToken().IsElevated())
	if before-size() < 250<<20 {
		t.Fatal("too little came back")
	}
	name += "-copy"
	if out, err := wsl(ctx, "--import-in-place", name, copied).CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	defer wsl(context.Background(), "--unregister", name).Run() // also deletes the copy
	if got := sh(sums); got != want {
		t.Fatalf("files changed\nbefore:\n%s\nafter:\n%s", want, got)
	}
}

func copyShared(from, to string) error {
	p, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return err
	}
	in := os.NewFile(uintptr(h), from)
	defer in.Close()
	out, err := os.Create(to)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
