//go:build windows

package main

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/windows/registry"
)

// wslScript does all the looking and deleting inside Linux. It holds the list
// of places it may touch; from here it only gets ids and project folders that
// its own scan found.
//
//go:embed wsl.sh
var wslScript string

// Distro is a Linux installation, or Docker's data disk, which can only be shrunk.
type Distro struct {
	Name   string `json:"name"`
	File   string `json:"file"`
	Size   int64  `json:"size"`
	Docker bool   `json:"docker"`
	Slack  int64  `json:"slack"` // what the last shrink could not give back
}

type LinuxItem struct {
	ID    string `json:"id"`
	Size  int64  `json:"size"`
	Count int64  `json:"count"`
	Held  int64  `json:"held"` // in use by a running program, so left alone
	Path  string `json:"path"`
	// Projects only.
	Kind     string `json:"kind,omitempty"`
	LastWork int64  `json:"lastWork,omitempty"`
}

type LinuxFile struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
}

// Look is what a scan inside one distribution found.
type Look struct {
	Name     string      `json:"name"`
	At       int64       `json:"at"` // when it finished
	Home     string      `json:"home"`
	Used     int64       `json:"used"`
	Items    []LinuxItem `json:"items"`
	Projects []LinuxItem `json:"projects"`
	Folders  []LinuxFile `json:"folders"`
	Files    []LinuxFile `json:"files"`
}

type LinuxDone struct {
	Kind  string `json:"kind"` // clean | shrink
	Name  string `json:"name"`
	Freed int64  `json:"freed"`
	Kept  int64  `json:"kept"` // things left because they were in use or changed
}

// LinuxPrefs is what the main scan does about Linux.
type LinuxPrefs struct {
	Skip bool   `json:"skip"`
	Name string `json:"name"` // which one, when there are several
}

func linuxFile() string { return filepath.Join(dataDir(), "linux.json") }

func readLinuxPrefs() LinuxPrefs {
	var p LinuxPrefs
	b, _ := os.ReadFile(linuxFile())
	if json.Unmarshal(b, &p) != nil {
		return LinuxPrefs{}
	}
	return p
}

func saveLinuxPrefs(arg string) error {
	var p LinuxPrefs
	if err := json.Unmarshal([]byte(arg), &p); err != nil {
		return err
	}
	b, _ := json.Marshal(p)
	return os.WriteFile(linuxFile(), b, 0o600)
}

type Linux struct {
	mu      sync.Mutex
	job     string // the phase the latest job began with, to tell whose error it is
	phase   string // "" | looking | cleaning | trimming | stopping | shrinking
	name    string
	working string
	percent int
	version int
	look    *Look
	last    *LinuxDone
	err     string
	cancel  context.CancelFunc
}

func distros() []Distro {
	out := []Distro{}
	const base = `Software\Microsoft\Windows\CurrentVersion\Lxss`
	root, err := registry.OpenKey(registry.CURRENT_USER, base, registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return out
	}
	defer root.Close()
	ids, _ := root.ReadSubKeyNames(-1)
	add := func(name, file string, docker bool) {
		if i, err := os.Stat(file); err == nil && i.Mode().IsRegular() {
			out = append(out, Distro{Name: name, File: file, Size: sizeOnDisk(file, i), Docker: docker})
		}
	}
	for _, id := range ids {
		k, err := registry.OpenKey(root, id, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		name, _, _ := k.GetStringValue("DistributionName")
		dir, _, _ := k.GetStringValue("BasePath")
		file, _, _ := k.GetStringValue("VhdFileName")
		v, _, _ := k.GetIntegerValue("Version")
		k.Close()
		if name == "" || dir == "" || v != 2 || strings.HasPrefix(name, "docker-desktop") {
			continue
		}
		if file == "" {
			file = "ext4.vhdx"
		}
		add(name, filepath.Join(strings.TrimPrefix(dir, `\\?\`), file), false)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Size > out[j].Size })
	for _, f := range []string{`disk\docker_data.vhdx`, `data\ext4.vhdx`} {
		add("Docker", filepath.Join(local(), "Docker", "wsl", f), true)
	}
	return out
}

func distro(name string, docker bool) (Distro, error) {
	for _, d := range distros() {
		if d.Name == name && d.Docker == docker {
			return d, nil
		}
	}
	return Distro{}, errors.New("That Linux isn’t installed any more")
}

func wsl(ctx context.Context, args ...string) *exec.Cmd {
	c := exec.CommandContext(ctx, sys32("wsl.exe"), args...)
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // no console window
	c.Env = append(os.Environ(), "WSL_UTF8=1")
	return c
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// runScript runs wsl.sh inside a distribution and hands over each line it
// prints. It fails unless the script reached its end.
func runScript(ctx context.Context, name string, args []string, line func([]string)) error {
	call := "main"
	for _, a := range args {
		if strings.ContainsAny(a, "\r\n\x00") {
			return errors.New("That name can’t be handled safely")
		}
		call += " " + shellQuote(a)
	}
	c := wsl(ctx, "-d", name, "--cd", "/", "--exec", "/bin/sh", "-s")
	c.Stdin = strings.NewReader(strings.ReplaceAll(wslScript, "\r\n", "\n") + "\n" + call + " </dev/null\n")
	var stderr bytes.Buffer
	c.Stderr = &stderr
	out, err := c.StdoutPipe()
	if err != nil {
		return err
	}
	if err := c.Start(); err != nil {
		return errors.New("Windows could not start Linux")
	}
	complete, failed, other := false, "", ""
	s := bufio.NewScanner(out)
	s.Buffer(nil, 1<<20)
	for s.Scan() {
		f := strings.Split(s.Text(), "\t")
		switch {
		case f[0] == "done":
			complete = true
		case f[0] == "error" && len(f) > 1:
			failed = f[1]
		case len(f) > 1:
			line(f)
		default:
			other = strings.TrimSpace(s.Text()) // wsl.exe explaining why it can't start
		}
	}
	err = c.Wait()
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case failed != "":
		return errors.New(failed)
	case !complete:
		if other == "" {
			other = strings.TrimSpace(stderr.String())
		}
		if other == "" && err != nil {
			other = err.Error()
		}
		return errors.New("Linux stopped before finishing. " + other)
	}
	return nil
}

func number(s string) int64 { n, _ := strconv.ParseInt(s, 10, 64); return n }

func lookInside(ctx context.Context, name string) (*Look, error) {
	l := &Look{Name: name, Items: []LinuxItem{}, Projects: []LinuxItem{}, Folders: []LinuxFile{}, Files: []LinuxFile{}}
	var dirs []LinuxFile
	err := runScript(ctx, name, []string{"scan"}, func(f []string) {
		switch {
		case f[0] == "home":
			l.Home = f[1]
		case f[0] == "used":
			l.Used = number(f[1]) << 10
		case f[0] == "rule" && len(f) == 6:
			l.Items = append(l.Items, LinuxItem{ID: f[1], Size: number(f[2]) << 10, Count: number(f[3]), Held: number(f[4]), Path: f[5]})
		case f[0] == "project" && len(f) == 6:
			l.Projects = append(l.Projects, LinuxItem{ID: "project:" + f[5], Size: number(f[1]) << 10, LastWork: number(f[2]), Held: number(f[3]), Kind: f[4], Path: f[5]})
		case f[0] == "file" && len(f) == 4:
			l.Files = append(l.Files, LinuxFile{f[3], number(f[1]) << 10, number(f[2])})
		case f[0] == "dir" && len(f) == 3:
			dirs = append(dirs, LinuxFile{Path: f[2], Size: number(f[1]) << 10})
		}
	})
	if err != nil {
		return nil, err
	}
	if d, err := distro(name, false); err == nil {
		_ = editWatch(func(w *Watch) { w.note(name, d.Size, l.Used, false) })
	}
	bySize := func(x []LinuxItem) { sort.Slice(x, func(i, j int) bool { return x[i].Size > x[j].Size }) }
	bySize(l.Items)
	bySize(l.Projects)
	l.At = now()
	sort.Slice(l.Files, func(i, j int) bool { return l.Files[i].Size > l.Files[j].Size })
	l.Folders = telling(dirs, append(append([]LinuxItem{}, l.Items...), l.Projects...))
	return l, nil
}

// telling picks the folders worth showing: not the ones already offered for
// cleaning, and not a folder whose size is mostly one of its listed subfolders.
func telling(dirs []LinuxFile, offered []LinuxItem) []LinuxFile {
	out := []LinuxFile{}
	inside := func(p, dir string) bool { return p == dir || strings.HasPrefix(p, dir+"/") }
	left := map[string]int64{} // without what is offered
	for _, d := range dirs {
		left[d.Path] = d.Size
		for _, o := range offered {
			if inside(d.Path, o.Path) {
				left[d.Path] = 0
				break
			}
			if inside(o.Path, d.Path) {
				left[d.Path] -= o.Size
			}
		}
	}
	for _, d := range dirs {
		n, kids := left[d.Path], int64(0)
		for _, k := range dirs {
			if filepath.ToSlash(filepath.Dir(k.Path)) == d.Path {
				kids += max(left[k.Path], 0)
			}
		}
		if n >= 300<<20 && kids*10 < n*6 {
			out = append(out, LinuxFile{Path: d.Path, Size: n})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Size > out[j].Size })
	if len(out) > 15 {
		out = out[:15]
	}
	return out
}

// begin starts one job at a time and keeps its result or error for the page.
func (x *Linux) begin(phase, name string, job func(context.Context) error) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.phase != "" {
		return errors.New("Already working")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	x.job, x.phase, x.name, x.working, x.percent, x.err, x.last, x.cancel = phase, phase, name, "", 0, "", nil, cancel
	go func() {
		err := job(ctx)
		cancel()
		x.mu.Lock()
		defer x.mu.Unlock()
		if errors.Is(err, context.DeadlineExceeded) {
			err = errors.New("Linux took too long to answer")
		}
		if err != nil && !errors.Is(err, context.Canceled) {
			x.err = err.Error()
		}
		x.phase = ""
		x.version++
	}()
	return nil
}

func (x *Linux) startLook(name string) error {
	if _, err := distro(name, false); err != nil {
		return err
	}
	return x.begin("looking", name, func(ctx context.Context) error {
		l, err := lookInside(ctx, name)
		if err == nil {
			x.mu.Lock()
			x.look = l
			x.mu.Unlock()
		}
		return err
	})
}

func (x *Linux) startClean(ids []string) error {
	x.mu.Lock()
	l := x.look
	x.mu.Unlock()
	if l == nil {
		return errors.New("Look inside Linux first")
	}
	known := map[string]bool{}
	for _, i := range append(append([]LinuxItem{}, l.Items...), l.Projects...) {
		known[i.ID] = true
	}
	args := []string{"clean"}
	for _, i := range ids {
		if known[i] {
			args = append(args, i)
		}
	}
	if len(args) == 1 {
		return errors.New("Nothing is selected")
	}
	return x.begin("cleaning", l.Name, func(ctx context.Context) error {
		done := &LinuxDone{Kind: "clean", Name: l.Name}
		run := &Run{At: now(), Drive: l.Name, Outcomes: []Outcome{}}
		err := runScript(ctx, l.Name, args, func(f []string) {
			if f[0] == "now" {
				x.mu.Lock()
				x.working = f[1]
				x.mu.Unlock()
			}
			if f[0] == "cleaned" && len(f) == 5 {
				o := Outcome{Name: "Linux: " + strings.TrimPrefix(f[1], "project:"), Bytes: number(f[2]) << 10, Skipped: number(f[4])}
				done.Freed += o.Bytes
				done.Kept += o.Skipped
				run.Outcomes = append(run.Outcomes, o)
			}
		})
		if len(run.Outcomes) > 0 {
			run.Freed, run.Removed = done.Freed, done.Freed
			record(run)
		}
		x.mu.Lock()
		x.last, x.phase = done, "looking"
		x.mu.Unlock()
		if err != nil {
			return err
		}
		fresh, err := lookInside(ctx, l.Name)
		x.mu.Lock()
		x.look = fresh // nil on error: never offer what may be gone
		x.mu.Unlock()
		return err
	})
}

// startShrink trims, stops all of WSL, and compacts one disk file.
func (x *Linux) startShrink(name string, docker bool) error {
	d, err := distro(name, docker)
	if err != nil {
		return err
	}
	phase := "trimming"
	if docker {
		phase = "stopping"
	}
	return x.begin(phase, name, func(ctx context.Context) error {
		freed, err := shrink(ctx, d, func(phase string, percent int) {
			x.mu.Lock()
			x.phase, x.percent = phase, percent
			x.mu.Unlock()
		})
		if err != nil {
			return err
		}
		record(&Run{At: now(), Drive: filepath.VolumeName(d.File) + `\`, Freed: freed, Removed: freed, Outcomes: []Outcome{{Name: d.Name + shrunkName, Bytes: freed}}})
		x.mu.Lock()
		x.last = &LinuxDone{Kind: "shrink", Name: name, Freed: freed}
		x.mu.Unlock()
		return nil
	})
}

func shrink(ctx context.Context, d Distro, step func(string, int)) (int64, error) {
	// Docker Desktop restarts its own Linux and would fight the shutdown.
	if running()["docker desktop.exe"] {
		return 0, errors.New("Quit Docker Desktop first, then try again")
	}
	var used int64
	if !d.Docker {
		if err := trim(ctx, d.Name); err != nil {
			return 0, err
		}
		used, _ = linuxUsed(ctx, d.Name)
	}
	// Windows keeps every Linux disk attached until all of WSL has stopped, so
	// stopping only this distribution would not release its file.
	step("stopping", 0)
	if out, err := wsl(ctx, "--shutdown").CombinedOutput(); err != nil {
		return 0, errors.New("Windows could not stop Linux. " + strings.TrimSpace(string(out)))
	}
	err := compact(d.File, 40*time.Second, func(p int) { step("shrinking", p) })
	if errors.Is(err, errDiskInUse) {
		return 0, errors.New("Something started Linux again before the disk file could shrink. Close Linux windows, VS Code and Docker Desktop, then try again")
	}
	if err != nil {
		return 0, err
	}
	i, err := os.Stat(d.File)
	if err != nil {
		return 0, err
	}
	size := sizeOnDisk(d.File, i)
	if used > 0 {
		_ = editWatch(func(w *Watch) { w.note(d.Name, size, used, true) })
	}
	return max(d.Size-size, 0), nil
}

// trim tells the disk which blocks are empty. It needs Linux's own
// administrator, which WSL gives to the Windows user who owns it.
func trim(ctx context.Context, name string) error {
	if out, err := wsl(ctx, "-d", name, "-u", "root", "--cd", "/", "--exec", "/bin/sh", "-c", "sync; PATH=/usr/sbin:/sbin:/usr/bin:/bin fstrim /").CombinedOutput(); err != nil {
		return errors.New("Linux could not mark its empty space, so nothing was changed. " + strings.TrimSpace(string(out)))
	}
	return nil
}

func (x *Linux) state() any {
	ds, notes, prefs := distros(), readWatch().Disks, readLinuxPrefs()
	for i := range ds {
		ds[i].Slack = notes[ds[i].Name].Slack
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	return map[string]any{"phase": x.phase, "name": x.name, "working": x.working, "percent": x.percent, "version": x.version,
		"look": x.look, "last": x.last, "error": x.err, "job": x.job, "distros": ds, "prefs": prefs}
}

func (x *Linux) stop() {
	x.mu.Lock()
	defer x.mu.Unlock()
	if x.phase == "looking" && x.cancel != nil {
		x.cancel()
	}
}

// reveal opens a folder the scan listed, through Windows' view of Linux files.
func (x *Linux) reveal(path string) error {
	x.mu.Lock()
	l := x.look
	x.mu.Unlock()
	if l == nil || !strings.HasPrefix(path, "/") || strings.ContainsAny(path, `\":`) {
		return errors.New("That can’t be opened in File Explorer")
	}
	return reveal(`\\wsl.localhost\` + l.Name + strings.ReplaceAll(path, "/", `\`))
}

func (x *Linux) call(method, arg string) (any, error) {
	switch method {
	case "linux":
		return x.state(), nil
	case "linuxLook":
		return nil, x.startLook(arg)
	case "linuxSet":
		return nil, saveLinuxPrefs(arg)
	case "linuxStop":
		x.stop()
		return nil, nil
	case "linuxClean":
		var ids []string
		if err := json.Unmarshal([]byte(arg), &ids); err != nil {
			return nil, err
		}
		return nil, x.startClean(ids)
	case "linuxShrink":
		return nil, x.startShrink(arg, false)
	case "dockerShrink":
		return nil, x.startShrink("Docker", true)
	case "linuxReveal":
		return nil, x.reveal(arg)
	}
	return nil, errors.New("unknown request")
}
