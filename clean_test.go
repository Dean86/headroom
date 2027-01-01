//go:build windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func put(t *testing.T, p string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
		t.Fatal(err)
	}
}
func exists(p string) bool { _, err := os.Lstat(p); return err == nil }
func tmp(t *testing.T) string {
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}
func junction(t *testing.T, link, target string) {
	t.Helper()
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v %s", err, out)
	}
}

func TestDryRunRemovesNothingAndMatchesRealRun(t *testing.T) {
	d := tmp(t)
	c := filepath.Join(d, "cache")
	put(t, filepath.Join(c, "a", "b", "x"), 1000)
	put(t, filepath.Join(c, "ro"), 500)
	os.Chmod(filepath.Join(c, "ro"), 0o444) // Go's module cache is read-only
	r := Rule{Globs: []string{c}}
	dry, err := r.run(true, nil)
	if err != nil || dry.Bytes != 1500 || dry.Files != 2 || !exists(filepath.Join(c, "ro")) {
		t.Fatalf("dry %+v %v", dry, err)
	}
	real, _ := r.run(false, nil)
	if real != dry {
		t.Fatalf("preview %+v, real %+v", dry, real)
	}
	if !exists(c) || exists(filepath.Join(c, "a")) || exists(filepath.Join(c, "ro")) {
		t.Fatal("should empty the cache and keep its folder")
	}
}

func TestJunctionInsideIsNotFollowed(t *testing.T) {
	d := tmp(t)
	precious := filepath.Join(d, "precious", "photo.jpg")
	put(t, precious, 10)
	c := filepath.Join(d, "cache")
	put(t, filepath.Join(c, "x"), 10)
	junction(t, filepath.Join(c, "link"), filepath.Dir(precious))
	got, _ := Rule{Globs: []string{c}}.run(false, nil)
	if !exists(precious) {
		t.Fatal("followed a junction and deleted its target")
	}
	if exists(filepath.Join(c, "link")) || got.Bytes != 10 {
		t.Fatalf("link should go, target not counted: %+v", got)
	}
}

func TestRelocatedCacheIsRefused(t *testing.T) {
	d := tmp(t)
	put(t, filepath.Join(d, "real", "x"), 10)
	junction(t, filepath.Join(d, "cache"), filepath.Join(d, "real"))
	if guard(filepath.Join(d, "cache")) == nil {
		t.Fatal("guard accepted a link")
	}
	Rule{Globs: []string{filepath.Join(d, "cache")}}.run(false, nil)
	if !exists(filepath.Join(d, "real", "x")) {
		t.Fatal("deleted through a link")
	}
	put(t, filepath.Join(d, "real", "sub", "y"), 10)
	if guard(filepath.Join(d, "cache", "sub")) == nil {
		t.Fatal("guard accepted a folder reached through a link")
	}
	if err := guard(filepath.Join(d, "real", "sub")); err != nil {
		t.Fatal(err)
	}
	s := NewScan(d)
	s.Run()
	if s.Root.Size != 20 || s.find(filepath.Join(d, "cache")) != nil {
		t.Fatal("scan followed a link", s.Root.Size)
	}
}

func TestTempJudgesWholeItems(t *testing.T) {
	d := tmp(t)
	put(t, filepath.Join(d, "old-dates-new-copy", "f"), 10)
	past := time.Now().Add(-30 * 24 * time.Hour)
	os.Chtimes(filepath.Join(d, "old-dates-new-copy", "f"), past, past)
	r := Rule{Globs: []string{d}, MinAge: 72 * time.Hour}
	if got, _ := r.run(false, nil); got.Files != 0 {
		t.Fatalf("removed a file created just now: %+v", got)
	}
	r.MinAge = time.Nanosecond
	time.Sleep(20 * time.Millisecond)
	if got, _ := r.run(false, nil); got.Files != 1 {
		t.Fatalf("old item stayed: %+v", got)
	}
}

func TestLockedFileIsSkipped(t *testing.T) {
	d := tmp(t)
	p := filepath.Join(d, "cache", "busy")
	put(t, p, 10)
	put(t, filepath.Join(d, "cache", "free"), 10)
	h := lockFile(t, p)
	defer h()
	got, _ := Rule{Globs: []string{filepath.Join(d, "cache")}}.run(false, nil)
	if got.Skipped != 1 || got.Bytes != 10 || !exists(p) {
		t.Fatalf("%+v", got)
	}
}

func TestGuardProtectsPersonalAndSystemFolders(t *testing.T) {
	h := home()
	for _, p := range []string{`C:\`, `C:\Users`, h, filepath.Join(h, "Documents"), filepath.Join(h, "Desktop"), filepath.Join(h, "AppData"),
		filepath.Join(h, "AppData", "Local"), os.Getenv("SystemRoot") + `\System32`, os.Getenv("SystemRoot") + `\Installer`, os.Getenv("ProgramFiles") + `\Common Files`, `relative\x`} {
		if guard(p) == nil {
			t.Errorf("guard allowed %s", p)
		}
	}
}

func TestArtifactNeedsManifest(t *testing.T) {
	d := `C:\projects\x`
	if artifactKind(d+`\target`, map[string]bool{}) != "" || artifactKind(d+`\node_modules`, map[string]bool{"readme.md": true}) != "" {
		t.Fatal("matched without a manifest")
	}
	if artifactKind(d+`\target`, map[string]bool{"cargo.toml": true}) == "" {
		t.Fatal("missed a Rust build")
	}
	if artifactKind(`C:\Users\a\AppData\Local\x\node_modules`, map[string]bool{"package.json": true}) != "" {
		t.Fatal("must not touch installed apps")
	}
}

func TestArtifactRechecksBeforeRemoval(t *testing.T) {
	// t.TempDir lives in AppData, which artifactKind excludes, so use the profile root.
	p, err := os.MkdirTemp(home(), "headroom-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(p)
	put(t, filepath.Join(p, "src.js"), 5)
	put(t, filepath.Join(p, "node_modules", "m", "i.js"), 5)
	a := &Artifact{Path: filepath.Join(p, "node_modules"), Project: p}
	if _, err := a.remove(nil); err == nil || !exists(a.Path) {
		t.Fatal("removed without package.json")
	}
	put(t, filepath.Join(p, "package.json"), 2)
	if _, err := a.remove(nil); err != nil || exists(a.Path) || !exists(filepath.Join(p, "src.js")) {
		t.Fatalf("remove: %v", err)
	}
}

func TestCapCutKeepsNewest(t *testing.T) {
	got := allButNewest([]string{`x\8.10.0.1`, `x\8.9.0.5`, `x\Resources`, `x\7.4.0.3037`})
	if len(got) != 2 || got[0] != `x\7.4.0.3037` || got[1] != `x\8.9.0.5` {
		t.Fatal(got)
	}
	if allButNewest([]string{`x\8.10.0.1`}) != nil {
		t.Fatal("must keep the only version")
	}
}

func TestScanTotalsAndArtifacts(t *testing.T) {
	p, err := os.MkdirTemp(home(), "headroom-test-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(p)
	put(t, filepath.Join(p, "app", "package.json"), 100)
	put(t, filepath.Join(p, "app", "node_modules", "big"), 6<<20)
	junction(t, filepath.Join(p, "loop"), p)
	s := NewScan(p)
	s.Run()
	if s.Root.Size != 6<<20+100 || s.Root.Files != 2 || len(s.Artifacts) != 1 || s.sizeOf(filepath.Join(p, "app")) != s.Root.Size {
		t.Fatalf("size %d files %d artifacts %d", s.Root.Size, s.Root.Files, len(s.Artifacts))
	}
}

func TestPreviewFromScanMatchesRealRun(t *testing.T) {
	d := tmp(t)
	c := filepath.Join(d, "cache")
	put(t, filepath.Join(c, "a", "x"), 700)
	put(t, filepath.Join(c, "y"), 300)
	junction(t, filepath.Join(c, "loop"), d)
	s := NewScan(d)
	s.Run()
	r := Rule{Globs: []string{c}}
	seen, err := r.preview(s, false)
	if err != nil {
		t.Fatal(err)
	}
	if real, _ := r.run(false, nil); real.Bytes != seen.Bytes || real.Bytes != 1000 {
		t.Fatalf("preview %+v, real %+v", seen, real)
	}
	if again, _ := r.preview(s, true); again.Bytes != 0 {
		t.Fatalf("after cleaning: %+v", again)
	}
}

func TestStopEndsScan(t *testing.T) {
	d := tmp(t)
	put(t, filepath.Join(d, "a", "x"), 10)
	s := NewScan(d)
	s.stop.Store(true)
	s.Run()
	if s.files.Load() != 0 {
		t.Fatal("kept reading after stop")
	}
}

func TestCleanableByFolder(t *testing.T) {
	d := tmp(t)
	put(t, filepath.Join(d, "app", "cache", "x"), 700)
	put(t, filepath.Join(d, "app", "keep"), 300)
	s := NewScan(d)
	s.Run()
	a := &App{scan: s, items: []Item{{Tier: "safe", Size: 700, Paths: []string{filepath.Join(d, "app", "cache")}}}}
	if got := a.cleanable(filepath.Join(d, "app"), 1000)["safe"]; got != 700 {
		t.Fatal("parent", got)
	}
	if got := a.cleanable(filepath.Join(d, "app", "cache"), 700)["safe"]; got != 700 {
		t.Fatal("itself", got)
	}
	if got := a.cleanable(filepath.Join(d, "ap"), 5)["safe"]; got != 0 {
		t.Fatal("similar name", got)
	}
}

// Someone with two drives who scans D: must not be offered, or lose, what is on C:.
func TestRulesStayOnTheScannedDrive(t *testing.T) {
	d := tmp(t)
	one, two := filepath.Join(d, "one"), filepath.Join(d, "two")
	put(t, filepath.Join(one, "cache", "x"), 500)
	put(t, filepath.Join(two, "cache", "x"), 300)
	r := Rule{Globs: []string{filepath.Join(d, "*", "cache")}, Drive: two + `\`}
	s := NewScan(two + `\`)
	s.Run()
	if seen, err := r.preview(s, false); err != nil || seen.Bytes != 300 {
		t.Fatalf("preview %+v, %v", seen, err)
	}
	if got, err := r.run(false, nil); err != nil || got.Bytes != 300 {
		t.Fatalf("real %+v, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(one, "cache", "x")); err != nil {
		t.Fatal("the other drive was cleaned too")
	}
}

func TestEveryRuleIsLimitedToItsDrive(t *testing.T) {
	for _, d := range append(fixedDrives(), `Q:\`) {
		for _, r := range rulesOn(d) {
			for _, p := range r.targets() {
				if !strings.EqualFold(filepath.VolumeName(p)+`\`, d) {
					t.Errorf("%s offers %s for drive %s", r.ID, p, d)
				}
			}
		}
	}
	found := false
	for _, d := range fixedDrives() {
		found = found || d == systemDrive()
	}
	if !found {
		t.Error("the Windows drive is missing from the list")
	}
}
