//go:build windows

package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

type Tally struct {
	Bytes   int64 `json:"bytes"`
	Files   int64 `json:"files"`
	Skipped int64 `json:"skipped"`
}

// guard is the last check before anything is removed, whatever asked for it.
func guard(path string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return fmt.Errorf("not a full path: %s", path)
	}
	// Every folder on the way down must be a real one.
	for p := path; filepath.Dir(p) != p; p = filepath.Dir(p) {
		if link, err := isLink(p); err != nil {
			return err
		} else if link {
			return fmt.Errorf("%s is a link to another place, so it was left alone", p)
		}
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if !strings.EqualFold(real, path) {
		return fmt.Errorf("%s is a link to %s, so it was left alone", path, real)
	}
	low := strings.ToLower(path)
	if strings.Count(low, `\`) < 2 {
		return errors.New("too close to the top of the drive")
	}
	h := strings.ToLower(home())
	protected := []string{h}
	for _, d := range []string{"desktop", "documents", "downloads", "pictures", "music", "videos", "onedrive", `appdata\local`, `appdata\roaming`, `appdata\locallow`, ".ssh"} {
		protected = append(protected, filepath.Join(h, d))
	}
	for _, p := range protected {
		if low == p || strings.HasPrefix(p, low+`\`) {
			return fmt.Errorf("%s holds personal files", path)
		}
	}
	for _, env := range []string{"SystemRoot", "ProgramFiles", "ProgramFiles(x86)", "ProgramData"} {
		if d := strings.ToLower(os.Getenv(env)); d != "" && (low == d || strings.HasPrefix(low, d+`\`)) {
			return fmt.Errorf("%s belongs to Windows or an installed program", path)
		}
	}
	return nil
}

// sweep measures (dry) or removes everything inside dir. The preview and the
// real run share this code, so what you are shown is what is removed.
// Links are removed as links; what they point to is never opened.
func sweep(dir string, dry bool, t *Tally, tick func(int64)) {
	entries, err := readDir(dir)
	if err != nil {
		t.Skipped++
	}
	for _, e := range entries {
		sweepOne(filepath.Join(dir, e.Name()), e, dry, t, tick)
	}
}

func sweepOne(full string, e os.DirEntry, dry bool, t *Tally, tick func(int64)) {
	info, err := e.Info()
	if err != nil {
		t.Skipped++
		return
	}
	if e.IsDir() && !isReparse(info) {
		sweep(full, dry, t, tick)
		if !dry {
			_ = os.Remove(full) // fails, correctly, when something inside was skipped
		}
		return
	}
	var size int64
	if !isReparse(info) {
		size = sizeOnDisk(full, info)
	}
	if !dry {
		if err := os.Remove(full); err != nil {
			t.Skipped++
			return
		}
	}
	t.Bytes += size
	t.Files++
	if tick != nil {
		tick(size)
	}
}

// newest finds the latest create or change time in a tree. Extracted archives
// keep old change dates, so creation time matters too.
func newest(full string, info os.FileInfo) time.Time {
	at := info.ModTime()
	if d := attrs(info); d != nil {
		if c := time.Unix(0, d.CreationTime.Nanoseconds()); c.After(at) {
			at = c
		}
	}
	if info.IsDir() && !isReparse(info) {
		entries, err := readDir(full)
		if err != nil {
			return time.Now() // unreadable: treat as in use
		}
		for _, e := range entries {
			i, err := e.Info()
			if err != nil {
				return time.Now()
			}
			if n := newest(filepath.Join(full, e.Name()), i); n.After(at) {
				at = n
			}
		}
	}
	return at
}

func (r Rule) run(dry bool, tick func(int64)) (Tally, error) {
	var t Tally
	var firstErr error
	for _, dir := range r.targets() {
		if err := guard(dir); err != nil {
			firstErr = err
			continue
		}
		if r.MinAge > 0 {
			entries, _ := readDir(dir)
			for _, e := range entries {
				full := filepath.Join(dir, e.Name())
				i, err := e.Info()
				if err != nil || time.Since(newest(full, i)) < r.MinAge {
					continue
				}
				sweepOne(full, e, dry, &t, tick)
			}
			continue
		}
		sweep(dir, dry, &t, tick)
		if r.Whole && !dry {
			_ = os.Remove(dir)
		}
	}
	return t, firstErr
}

func (r Rule) preview(s *Scan, walk bool) (Tally, error) {
	if r.MinAge > 0 || walk {
		return r.run(true, nil)
	}
	var t Tally
	var firstErr error
	for _, dir := range r.targets() {
		if err := guard(dir); err != nil {
			firstErr = err
			continue
		}
		n := s.find(dir)
		if n == nil { // on a drive that wasn't scanned, or new since
			sweep(dir, true, &t, nil)
			continue
		}
		t.Bytes += n.Size
		t.Files += n.Files
	}
	return t, firstErr
}

func (a *Artifact) remove(tick func(int64)) (Tally, error) {
	var t Tally
	if err := guard(a.Path); err != nil {
		return t, err
	}
	// Prove it again: the project may have changed since the scan.
	sib := map[string]bool{}
	entries, err := readDir(a.Project)
	if err != nil {
		return t, err
	}
	for _, e := range entries {
		sib[strings.ToLower(e.Name())] = true
	}
	if artifactKind(a.Path, sib) == "" {
		return t, fmt.Errorf("%s no longer looks rebuildable", a.Path)
	}
	sweep(a.Path, false, &t, tick)
	if err := os.Remove(a.Path); err != nil && !errors.Is(err, syscall.ERROR_DIR_NOT_EMPTY) && !os.IsNotExist(err) {
		return t, err
	}
	return t, nil
}
