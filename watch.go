//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// "Keep an eye on my disk": what is worth a notification, and when. Everything
// here is measured on this PC, without AI or network. It only looks and tells:
// nothing in this file deletes, and it never starts Linux.

const (
	day        = 86400
	lowSpace   = 20 << 30
	almostFull = 5 << 30
	bigGrowth  = 5 << 30
	bigShrink  = 10 << 30
	bigSafe    = 5 << 30
)

type Finding struct {
	ID     string `json:"id"`
	Page   string `json:"page"`
	Title  string `json:"title"`
	Text   string `json:"text"`
	Urgent bool   `json:"urgent"`
}

// DiskNote remembers how full a Linux was, because looking needs it running.
type DiskNote struct {
	Used int64 `json:"used"`
	// Slack is what the last shrink could not give back, so it isn't promised again.
	Slack int64 `json:"slack"`
	At    int64 `json:"at"`
}

type Watch struct {
	On        bool                `json:"on"`
	Asked     bool                `json:"asked"` // on or off was the user's own choice
	LastCheck int64               `json:"lastCheck"`
	LastScan  int64               `json:"lastScan"`
	LastTold  int64               `json:"lastTold"`
	Snooze    int64               `json:"snooze"`
	Told      map[string]int64    `json:"told"`
	Muted     map[string]string   `json:"muted"` // id to title
	Finding   *Finding            `json:"finding"`
	Scanned   []Finding           `json:"scanned"` // from the last full scan
	Disks     map[string]DiskNote `json:"disks"`
	Open      string              `json:"open"` // page the window should show
	OpenAt    int64               `json:"openAt"`
}

func watchFile() string { return filepath.Join(dataDir(), "watch.json") }

func readWatch() *Watch {
	w := &Watch{}
	b, _ := os.ReadFile(watchFile())
	if json.Unmarshal(b, w) != nil {
		w = &Watch{}
	}
	if w.Told == nil {
		w.Told = map[string]int64{}
	}
	if w.Muted == nil {
		w.Muted = map[string]string{}
	}
	if w.Disks == nil {
		w.Disks = map[string]DiskNote{}
	}
	return w
}

// editWatch changes the shared file. The window and the watcher are separate
// programs, so a Windows-wide lock keeps them from overwriting each other.
func editWatch(change func(*Watch)) error {
	runtime.LockOSThread() // the lock belongs to a thread
	defer runtime.UnlockOSThread()
	name, _ := windows.UTF16PtrFromString(`Local\Headroom.Watch.File`)
	m, err := windows.CreateMutex(nil, false, name)
	if m == 0 {
		return err
	}
	defer windows.CloseHandle(m)
	if r, err := windows.WaitForSingleObject(m, 5000); r != windows.WAIT_OBJECT_0 && r != windows.WAIT_ABANDONED {
		return errors.Join(errors.New("The settings are busy. Try again"), err)
	}
	defer windows.ReleaseMutex(m)
	w := readWatch()
	change(w)
	b, _ := json.Marshal(w)
	tmp := watchFile() + ".new"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, watchFile())
}

func (w *Watch) note(name string, size, used int64, shrunk bool) {
	d, known := w.Disks[name]
	if !known && !shrunk { // shrunk by a version that didn't remember the rest
		for _, r := range history() {
			for _, o := range r.Outcomes {
				shrunk = shrunk || o.Error == "" && o.Name == name+shrunkName
			}
		}
	}
	if shrunk {
		d.Slack = max(size-used, 0)
	}
	d.Used, d.At = used, now()
	w.Disks[name] = d
}

const shrunkName = " disk file made smaller"

// judge lists what is worth telling now, most important first.
func (w *Watch) judge(free, total int64, disks []Distro, at int64) []Finding {
	out := []Finding{}
	if total > 0 {
		drive := strings.TrimSuffix(systemDrive(), `\`)
		text := "Open Headroom to see what can be cleared."
		if free < min(almostFull, total/20) {
			out = append(out, Finding{"full", "clean", "Drive " + drive + " is almost full", "Only " + gb(free) + " is free. Programs and updates may start to fail. " + text, true})
		} else if free < min(lowSpace, total/10) {
			out = append(out, Finding{"low", "clean", gb(free) + " left on drive " + drive, "Space is running low. " + text, false})
		}
	}
	if at-w.LastScan < 2*day {
		out = append(out, w.Scanned...)
	}
	for _, d := range disks {
		n, ok := w.Disks[d.Name]
		if ok && !d.Docker && at-n.At < day {
			if gain := d.Size - n.Used - n.Slack; gain >= bigShrink {
				out = append(out, Finding{"shrink:" + d.Name, "linux", d.Name + " can give back about " + gb(gain), "Its disk file is much larger than what is inside. Shrinking it closes Linux, so pick a good moment.", false})
			}
		}
	}
	return out
}

// choose picks at most one thing to tell: once a day at most, the same thing
// not again for a week. Only an almost full drive may ask sooner.
func (w *Watch) choose(fs []Finding, at int64) *Finding {
	for i, f := range fs {
		if w.Muted[f.ID] != "" || at < w.Snooze {
			continue
		}
		again, quiet := int64(7*day), int64(day)
		if f.ID == "low" {
			again = 3 * day
		}
		if f.Urgent {
			again, quiet = 4*3600, 0
		}
		if t, ok := w.Told[f.ID]; ok && at-t < again || at-w.LastTold < quiet {
			continue
		}
		return &fs[i]
	}
	return nil
}

// told records a notification that was really shown.
func (w *Watch) told(f Finding, at int64) {
	w.Finding, w.LastTold, w.Told[f.ID] = &f, at, at
}

// settle drops a finding that is no longer true.
func (w *Watch) settle(fs []Finding) {
	if w.Finding == nil {
		return
	}
	for _, f := range fs {
		if f.ID == w.Finding.ID {
			return
		}
	}
	w.Finding = nil
}

// notable turns a finished scan into findings.
func (a *App) notable() []Finding {
	out := []Finding{}
	long, err := a.growth("")
	if err != nil {
		return out
	}
	if left := long.FullAt - long.At; long.FullAt > 0 && left < 7*day {
		when := fmt.Sprintf("in about %d days", max(left/day, 1))
		out = append(out, Finding{"soon", "grew", "Your disk will be full " + when, "That is at the pace of the last " + fmt.Sprint(max((long.At-long.Since)/day, 1)) + " days. See what is growing.", false})
	}
	if n := len(long.Days); n > 0 {
		if short, err := a.growth(long.Days[n-1]); err == nil && short.At-short.Since < 4*day {
			usual := map[string]float64{} // per second
			if span := long.At - long.Since; long.Day != short.Day && span > 0 {
				for _, r := range long.Rows {
					usual[r.Key] = float64(r.Gain) / float64(span)
				}
			}
			for _, r := range short.Rows { // largest first
				if r.Key == "hidden" || r.Key == "page file" || r.Key == "hibernation file" {
					continue
				}
				if r.Gain >= bigGrowth && float64(r.Gain) >= 3*usual[r.Key]*float64(short.At-short.Since) {
					since := "since yesterday"
					if d := (short.At - short.Since + day/2) / day; d > 1 {
						since = fmt.Sprintf("in %d days", d)
					}
					out = append(out, Finding{"grow:" + r.Key, "grew", r.Name + " grew " + gb(r.Gain) + " " + since, "That is more than usual. See where the space went.", false})
					break
				}
			}
		}
	}
	var safe int64
	for _, i := range a.items {
		if i.Tier == "safe" && len(i.Blockers) == 0 {
			safe += i.Size
		}
	}
	if safe >= bigSafe {
		out = append(out, Finding{"safe", "clean", gb(safe) + " can be cleared safely", "These are leftovers that programs make again by themselves. You choose what goes.", false})
	}
	return out
}

// daily is the full look at the system drive.
func daily() ([]Finding, error) {
	d := systemDrive()
	a := &App{phase: "ready", drive: d, scan: NewScan(d)}
	a.scan.Run()
	if a.scan.Root.Size == 0 {
		return nil, errors.New("nothing could be read")
	}
	a.items = measure(a.scan, nil, func(string) {})
	out := a.notable()
	err := keep(d, a.scan.snapshot(a.scan.owners()))
	a = nil
	debug.FreeOSMemory()
	return out, err
}

// peekLinux asks how full each Linux is, but only those already running.
func peekLinux() {
	ctx, stop := context.WithTimeout(context.Background(), 30*time.Second)
	defer stop()
	out, err := wsl(ctx, "--list", "--running", "--quiet").Output()
	if err != nil {
		return
	}
	live := map[string]bool{}
	for _, l := range strings.Split(strings.ReplaceAll(string(out), "\x00", ""), "\n") {
		live[strings.TrimSpace(l)] = true
	}
	for _, d := range distros() {
		if !d.Docker && live[d.Name] {
			if used, err := linuxUsed(ctx, d.Name); err == nil {
				_ = editWatch(func(w *Watch) { w.note(d.Name, d.Size, used, false) })
			}
		}
	}
}

func linuxUsed(ctx context.Context, name string) (int64, error) {
	out, err := wsl(ctx, "-d", name, "--cd", "/", "--exec", "/bin/sh", "-c", "PATH=/usr/bin:/bin; df -Pk / | tail -n 1").Output()
	if err != nil {
		return 0, err
	}
	f := strings.Fields(string(out))
	if len(f) < 6 || number(f[2]) == 0 {
		return 0, errors.New("no answer")
	}
	return number(f[2]) << 10, nil
}

// The watcher runs until sign-out. Headroom doesn't add itself to what starts
// with Windows: antivirus tools rightly distrust unsigned programs that do.
func setWatch(on bool) error {
	if err := editWatch(func(w *Watch) { w.On, w.Asked, w.Snooze = on, true, 0 }); err != nil {
		return err
	}
	if !on {
		stopWatcher()
		return nil
	}
	return launch("--watch")
}

// resumeWatch runs when the window opens and brings the watcher back.
func resumeWatch() {
	if readWatch().On && watcherWindow() == 0 {
		_ = launch("--watch")
	}
}

// watchOnClose runs after the window closed. Someone who never chose is asked
// once whether to keep watching from the tray; the answer is remembered.
func watchOnClose() {
	if w := readWatch(); w.On || w.Asked {
		resumeWatch()
		return
	}
	yes := make(chan bool)
	go func() { // on its own thread, where the closed window's quit message can't end it
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		r, _, _ := user32.NewProc("MessageBoxW").Call(0, uintptr(unsafe.Pointer(utf16(watchQuestion))), uintptr(unsafe.Pointer(utf16("Headroom"))), 0x4|0x20|0x10000)
		yes <- r == 6
	}()
	_ = setWatch(<-yes)
}

const watchQuestion = "Keep an eye on your disk while Headroom is closed?\n\n" +
	"An icon near the clock tells you when space runs low or something needs attention. It never deletes anything, and it stays until you sign out or restart.\n\n" +
	"You can change this later on the System page."

func launch(args ...string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	c := exec.Command(exe, args...)
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
	if err := c.Start(); err != nil {
		return err
	}
	return c.Process.Release()
}

// takeOpen returns the page a notification asked for, once.
func takeOpen() string {
	w := readWatch()
	if w.Open == "" {
		return ""
	}
	_ = editWatch(func(x *Watch) { x.Open = "" })
	if now()-w.OpenAt > 60 {
		return ""
	}
	return w.Open
}

func watchCall(method, arg string) (any, error) {
	switch method {
	case "watch":
		w := readWatch()
		return map[string]any{"on": w.On, "running": watcherWindow() != 0, "lastCheck": w.LastCheck, "lastScan": w.LastScan, "snooze": w.Snooze, "finding": w.Finding, "muted": w.Muted}, nil
	case "watchSet":
		return nil, setWatch(arg == "on")
	case "watchLater":
		return nil, editWatch((*Watch).later)
	case "watchDismiss":
		return nil, editWatch(func(w *Watch) { w.Finding = nil })
	case "watchMute":
		return nil, editWatch(func(w *Watch) {
			if f := w.Finding; f != nil && f.ID == arg && !f.Urgent {
				w.Muted[f.ID], w.Finding = f.Title, nil
			}
		})
	case "watchUnmute":
		return nil, editWatch(func(w *Watch) { delete(w.Muted, arg) })
	}
	return nil, errors.New("unknown request")
}

// later stays quiet for a day, after which the same thing may be told again.
func (w *Watch) later() {
	w.Snooze = now() + day
	if w.Finding != nil {
		delete(w.Told, w.Finding.ID)
	}
	w.Finding = nil
}
