//go:build windows

package main

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

const giB = int64(1) << 30

func ids(fs []Finding) string {
	s := []string{}
	for _, f := range fs {
		s = append(s, f.ID)
	}
	return strings.Join(s, " ")
}

func TestWatchJudgesSpaceAndLinux(t *testing.T) {
	at := now()
	w := &Watch{LastScan: at, Disks: map[string]DiskNote{"Ubuntu": {Used: 44 * giB, Slack: 14 * giB, At: at}}}
	for _, c := range []struct {
		free, disk int64
		want       string
	}{
		{43 * giB, 58 * giB, ""}, // what a shrink left behind isn't promised again
		{43 * giB, 69 * giB, "shrink:Ubuntu"},
		{15 * giB, 58 * giB, "low"},
		{3 * giB, 58 * giB, "full"},
	} {
		if got := ids(w.judge(c.free, 476*giB, []Distro{{Name: "Ubuntu", Size: c.disk}}, at)); got != c.want {
			t.Errorf("%d free, disk %d: %q, want %q", c.free/giB, c.disk/giB, got, c.want)
		}
	}
	if got := ids(w.judge(5*giB, 32*giB, nil, at)); got != "" {
		t.Error("a small drive isn't low at 5 GB:", got)
	}
	if got := ids(w.judge(43*giB, 476*giB, []Distro{{Name: "Ubuntu", Size: 90 * giB}}, at+2*day)); got != "" {
		t.Error("used an old look inside Linux:", got)
	}
}

func TestWatchStaysQuiet(t *testing.T) {
	at := now()
	w := &Watch{Told: map[string]int64{}, Muted: map[string]string{}}
	low, safe, full := Finding{ID: "low", Title: "l"}, Finding{ID: "safe", Title: "s"}, Finding{ID: "full", Title: "f", Urgent: true}
	pick := func(at int64, fs ...Finding) string {
		if f := w.choose(fs, at); f != nil {
			w.told(*f, at)
			return f.ID
		}
		return ""
	}
	for i, c := range []struct {
		after int64
		fs    []Finding
		want  string
	}{
		{0, []Finding{low, safe}, "low"},
		{3600, []Finding{low, safe}, ""}, // one a day
		{3600, []Finding{full}, "full"},  // unless almost full
		{2 * 3600, []Finding{full}, ""},  // and even that not all the time
		{6 * 3600, []Finding{full}, "full"},
		{2 * day, []Finding{low, safe}, "safe"}, // low was told two days ago
		{3*day + 1, []Finding{low, safe}, "low"},
		{5 * day, []Finding{safe}, ""},
		{10 * day, []Finding{safe}, "safe"},
	} {
		if got := pick(at+c.after, c.fs...); got != c.want {
			t.Errorf("step %d: %q, want %q", i, got, c.want)
		}
	}
	w.later()
	if w.Finding != nil || w.choose([]Finding{safe, full}, at+3600) != nil {
		t.Error("told something after Remind me tomorrow")
	}
	if f := w.choose([]Finding{safe}, at+20*day); f == nil {
		t.Error("never came back")
	}
	w.Muted["safe"] = "s"
	if w.choose([]Finding{safe}, at+20*day) != nil {
		t.Error("told something muted")
	}
	w.Finding = &low
	if w.settle([]Finding{low}); w.Finding == nil {
		t.Error("dropped something still true")
	}
	if w.settle([]Finding{safe}); w.Finding != nil {
		t.Error("kept something no longer true")
	}
}

func TestWatchFileIsSharedSafely(t *testing.T) {
	fakePC(t)
	if readWatch().On {
		t.Fatal("must be off until switched on")
	}
	var g sync.WaitGroup
	for i := 0; i < 20; i++ {
		g.Add(1)
		go func() { defer g.Done(); _ = editWatch(func(w *Watch) { w.LastCheck++ }) }()
	}
	g.Wait()
	if n := readWatch().LastCheck; n != 20 {
		t.Fatal("lost changes:", n)
	}
	_ = editWatch(func(w *Watch) { w.Open, w.OpenAt = "linux", now(); w.Finding = &Finding{ID: "full", Urgent: true} })
	if takeOpen() != "linux" || takeOpen() != "" {
		t.Fatal("a page is opened once")
	}
	_, _ = watchCall("watchMute", "full")
	if len(readWatch().Muted) != 0 {
		t.Fatal("an almost full drive can't be muted")
	}
	os.WriteFile(watchFile(), []byte("{broken"), 0o600)
	if readWatch().On {
		t.Fatal("a broken file must mean off")
	}
}

func TestSlackFromAnEarlierShrink(t *testing.T) {
	fakePC(t)
	w := readWatch()
	w.note("Debian", 50*giB, 30*giB, false)
	record(&Run{At: 1, Outcomes: []Outcome{{Name: "Ubuntu" + shrunkName}}})
	w.note("Ubuntu", 58*giB, 44*giB, false)
	if w.Disks["Debian"].Slack != 0 || w.Disks["Ubuntu"].Slack != 14*giB {
		t.Fatalf("%+v", w.Disks)
	}
	w.note("Ubuntu", 80*giB, 50*giB, false)
	if w.Disks["Ubuntu"].Slack != 14*giB {
		t.Fatal("only a shrink changes it")
	}
}

func TestNotableGrowth(t *testing.T) {
	d, h := fakePC(t)
	put(t, filepath.Join(h, "AppData", "Local", "CapCut", "a"), 1<<20)
	a := scanned(d)
	a.scan.Total = 400 * giB
	s := a.scan
	earlier := func(days, capcut, used int64) {
		n := s.snapshot(s.owners())
		n.At, n.Used = s.At-days*day, used
		n.Owners["capcut"] = capcut
		if err := keep(d, n); err != nil {
			t.Fatal(err)
		}
	}
	size := s.owners()["capcut"].Size
	s.Used = 380 * giB
	earlier(10, size-9*giB, 340*giB) // 40 GB in ten days, 20 GB left
	earlier(1, size-8*giB, 370*giB)  // most of CapCut's growth is from yesterday
	a.items = []Item{{Tier: "safe", Size: 6 * giB}, {Tier: "safe", Size: 9 * giB, Blockers: []string{"x"}}, {Tier: "choice", Size: 50 * giB}}
	fs := a.notable()
	if got := ids(fs); got != "soon grow:capcut safe" {
		t.Fatal(got)
	}
	if fs[1].Title != "CapCut grew 8.0 GB since yesterday" || fs[2].Title != "6.0 GB can be cleared safely" {
		t.Fatal(fs)
	}
	earlier(1, size-1*giB, 379*giB)
	earlier(10, size-60*giB, 379*giB)
	if got := ids(a.notable()); got != "safe" {
		t.Fatal("told about ordinary growth:", got)
	}
}
