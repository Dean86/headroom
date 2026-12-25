//go:build windows

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func row(g *Growth, key string) *Change {
	for i := range g.Rows {
		if g.Rows[i].Key == key {
			return &g.Rows[i]
		}
	}
	return nil
}

// fakePC makes a small drive with a profile on it and returns both paths.
func fakePC(t *testing.T) (drive, profile string) {
	drive, err := os.MkdirTemp(home(), "headroom-test-") // project folders in AppData are ignored, so not in Temp
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(drive) })
	profile = filepath.Join(drive, "Users", "me")
	t.Setenv("USERPROFILE", profile)
	return
}

func scanned(drive string) *App {
	s := NewScan(drive)
	s.Run()
	return &App{phase: "ready", drive: drive, scan: s}
}

func TestOwnersAddUpAndMergeAnApp(t *testing.T) {
	d, h := fakePC(t)
	const mb = 1 << 20
	put(t, filepath.Join(d, "top.bin"), 1*mb)
	put(t, filepath.Join(d, "Program Files", "CapCut", "a"), 2*mb)
	put(t, filepath.Join(h, "AppData", "Local", "CapCut", "b"), 3*mb)
	put(t, filepath.Join(h, "AppData", "Local", "Google", "Chrome", "c"), 4*mb)
	put(t, filepath.Join(h, "AppData", "Local", "Packages", "5319275A.WhatsAppDesktop_cv1g", "d"), 5*mb)
	put(t, filepath.Join(d, "Program Files (x86)", "Steam", "steamapps", "common", "Big Game", "e"), 6*mb)
	put(t, filepath.Join(h, "Documents", "app", "package.json"), 1)
	put(t, filepath.Join(h, "Documents", "app", "node_modules", "f"), 7*mb)
	put(t, filepath.Join(d, "Users", "other", "Documents", "g"), 8*mb)
	s := scanned(d).scan
	o := s.owners()
	for k, want := range map[string]int64{"capcut": 5 * mb, "chrome": 4 * mb, "whatsapp": 5 * mb, "big game": 6 * mb, "project packages": 7 * mb, "documents": 1, "user account other": 8 * mb, "files at the top of the drive": mb} {
		if o[k] == nil || o[k].Size != want || o[k].Fresh != want {
			t.Errorf("%s: got %+v, want %d", k, o[k], want)
		}
	}
	var sum int64
	for _, x := range o {
		sum += x.Size
	}
	if sum != s.Root.Size {
		t.Fatalf("owners add up to %d, the scan to %d", sum, s.Root.Size)
	}
}

func TestLinuxDiskIsTakenOutOfItsApp(t *testing.T) {
	d, h := fakePC(t)
	vm := filepath.Join(h, "AppData", "Local", "Packages", "Canonical.Ubuntu20.04LTS_x", "LocalState", "ext4.vhdx")
	put(t, vm, bigFile)
	put(t, filepath.Join(filepath.Dir(vm), "note"), 10)
	o := scanned(d).scan.owners()
	if o["linux (wsl)"].Size != bigFile || o["ubuntu20 04lts"].Size != 10 {
		t.Fatalf("%+v %+v", o["linux (wsl)"], o["ubuntu20 04lts"])
	}
}

func TestGrowthFirstLookThenComparison(t *testing.T) {
	d, h := fakePC(t)
	const mb = 1 << 20
	put(t, filepath.Join(h, "AppData", "Local", "CapCut", "Apps", "1", "a"), 120*mb)
	put(t, filepath.Join(h, "Videos", "old.mp4"), 110*mb)
	put(t, filepath.Join(h, "Music", "same"), 60*mb)
	a := scanned(d)
	g, err := a.growth("")
	if err != nil || !g.First || row(g, "capcut").Gain != 120*mb {
		t.Fatalf("first look: %+v %v", g, err)
	}
	// Pretend that scan was ten days ago, with a cleanup since.
	old := a.scan.snapshot(a.scan.owners())
	old.At -= 10 * 86400
	if err := keep(d, old); err != nil {
		t.Fatal(err)
	}
	record(&Run{At: old.At + 60, Drive: d, Freed: 500 * mb})
	record(&Run{At: old.At + 60, Drive: `Z:\`, Freed: 900 * mb}) // another drive
	put(t, filepath.Join(h, "AppData", "Local", "CapCut", "Apps", "2", "b"), 150*mb)
	os.Remove(filepath.Join(h, "Videos", "old.mp4"))
	b := scanned(d)
	b.scan.Used, b.scan.Total = old.Used+1000*mb, old.Used+4000*mb // 3000 MB free
	g, err = b.growth("")
	if err != nil || g.First || g.Gain != 1000*mb || g.Cleared != 500*mb {
		t.Fatalf("comparison: %+v %v", g, err)
	}
	c := row(g, "capcut")
	if c == nil || c.Gain != 150*mb || len(c.Places) == 0 || filepath.Base(c.Places[0].Path) != "2" {
		t.Fatalf("capcut: %+v", c)
	}
	if v := row(g, "videos"); v == nil || v.Gain != -110*mb {
		t.Fatalf("videos: %+v", v)
	}
	if row(g, "music") != nil {
		t.Fatal("something unchanged is listed")
	}
	// 1500 MB in ten days leaves twenty for 3000 MB.
	if days := float64(g.FullAt-b.scan.At) / 86400; days < 19.9 || days > 20.1 {
		t.Fatalf("full in %.2f days", days)
	}
	if _, err := b.growth(`..\..\x`); err == nil {
		t.Fatal("accepted a day that isn't one")
	}
}

func TestScanRecordsAreThinnedAndForgotten(t *testing.T) {
	d, _ := fakePC(t)
	other := filepath.Join(scansDir(), "notes.txt")
	put(t, other, 5)
	at := time.Date(2026, 12, 23, 12, 0, 0, 0, time.Local)
	for i := 800; i > 0; i-- { // the names are all that thinning looks at
		if err := os.WriteFile(filepath.Join(scansDir(), scanPrefix(d)+at.AddDate(0, 0, -i).Format("2006-01-02")+".json.gz"), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := keep(d, &Snapshot{At: at.Unix()}); err != nil {
		t.Fatal(err)
	}
	n := pastScans(d)
	if len(n) < 80 || len(n) > 90 || n[len(n)-1] != "2026-12-23" {
		t.Fatalf("%d kept, last %s", len(n), n[len(n)-1])
	}
	if err := forgetScans(); err != nil || len(pastScans(d)) != 0 || !exists(other) {
		t.Fatal("should remove its own records and nothing else")
	}
}
