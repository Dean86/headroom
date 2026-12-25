//go:build windows

package main

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// This file answers "What filled my disk?". Each scan leaves a small record of
// sizes on this PC, and a later scan is compared with it.

const (
	freshDays   = 30        // how far back the first look goes
	noteworthy  = 50 << 20  // smaller changes aren't shown
	folderFloor = 100 << 20 // smaller folders aren't recorded
)

type root struct {
	node *Node
	path string
}

// Owner is an app or a kind of file that space is credited to. Owners never
// overlap, so their changes add up.
type Owner struct {
	Key   string
	Name  string
	Size  int64
	Fresh int64
	roots []root
	file  string // set when the owner is a single file
}

type Snapshot struct {
	At      int64             `json:"at"`
	Used    int64             `json:"used"`
	Seen    int64             `json:"seen"`
	Owners  map[string]int64  `json:"owners"`
	Names   map[string]string `json:"names"`
	Folders map[string]int64  `json:"folders"`
}

// own is what a folder holds without the rebuildable project folders inside,
// which are credited to their own group.
func (n *Node) own() int64 {
	if n.built {
		return n.Size
	}
	return n.Size - n.Packs
}

// vendors hold several products, so the folder below names the app.
var vendors = map[string]bool{"google": true, "microsoft": true, "adobe": true, "mozilla": true, "jetbrains": true, "programs": true, "packages": true,
	"steam": true, "steamlibrary": true, "steamapps": true, "epic games": true, "xboxgames": true, "riot games": true}

var aliases = map[string]string{"temp": "Temporary files", "npm-cache": "npm", "pnpm-store": "pnpm", "capcut drafts": "CapCut", "edgewebview": "Edge WebView", "edgecore": "Edge",
	"whatsappdesktop": "WhatsApp", "spotifymusic": "Spotify", "$recycle.bin": "Recycle Bin", "microsoft vs code": "VS Code", "code": "VS Code", "vscode": "VS Code", ".vscode": "VS Code",
	"go-build": "Go", "go": "Go", ".cursor": "Cursor", ".gradle": "Gradle", ".android": "Android", ".cache": "Tool caches (.cache)", ".ollama": "Ollama", ".docker": "Docker",
	"crashdumps": "Crash dumps", "system volume information": "Restore points", "windowsapps": "Store apps", "package cache": "Installer packages", "obs-studio": "OBS Studio",
	"windows": "Windows", "$winreagent": "Windows recovery update", "msteams": "Teams", "office": "Microsoft Office", "clicktorun": "Microsoft Office", "microsoft onedrive": "OneDrive app",
	".pnpm-store": "pnpm", "pnpm": "pnpm", "googleupdater": "Google Updater", "edgeupdate": "Edge", "acrobat dc": "Acrobat"}

// opens says whether a folder only groups others, so its children are looked
// at one by one. p is relative to the drive and in lower case.
func opens(p, homeRel string) bool {
	switch p {
	case "", "users", "program files", "program files (x86)", "programdata", homeRel, homeRel + `\appdata`, homeRel + `\appdata\local`, homeRel + `\appdata\roaming`, homeRel + `\appdata\locallow`:
		return true
	}
	parent, name := filepath.Dir(p), filepath.Base(p)
	if parent == "." {
		parent = ""
	}
	if name == "common" {
		return filepath.Base(parent) == "steamapps"
	}
	return vendors[name] && opens(parent, homeRel)
}

func ownerName(p, homeRel string, name string) string {
	parent := filepath.Dir(p)
	if parent == "users" {
		return "User account " + name
	}
	if filepath.Base(parent) == "packages" { // Publisher.App_hash
		name, _, _ = strings.Cut(name, "_")
		if _, after, ok := strings.Cut(name, "."); ok {
			name = after
		}
		name = strings.ReplaceAll(name, ".", " ")
	}
	if n := strings.TrimSuffix(name, "-updater"); n != "" { // left by app installers
		name = n
	}
	if a, ok := aliases[strings.ToLower(name)]; ok {
		return a
	}
	return name
}

func (s *Scan) rel(path string) string {
	return strings.Trim(strings.TrimPrefix(strings.ToLower(path), strings.ToLower(s.Drive)), `\`)
}

// owners credits everything the scan saw to an app or a kind of file.
func (s *Scan) owners() map[string]*Owner {
	out := map[string]*Owner{}
	homeRel := s.rel(home())
	get := func(name string) *Owner {
		k := strings.ToLower(name)
		if out[k] == nil {
			out[k] = &Owner{Key: k, Name: name}
		}
		return out[k]
	}
	var visit func(n *Node, path string)
	name := func(path string) string { return ownerName(s.rel(path), homeRel, filepath.Base(path)) }
	loose := func(path string) string {
		switch s.rel(path) {
		case "":
			return "Files at the top of the drive"
		case homeRel:
			return "Files in your user folder"
		}
		return name(path)
	}
	visit = func(n *Node, path string) {
		if n.built {
			return
		}
		if !opens(s.rel(path), homeRel) {
			o := get(name(path))
			o.Size += n.own()
			o.Fresh += n.Fresh
			o.roots = append(o.roots, root{n, path})
			return
		}
		if n.Own > 0 {
			o := get(loose(path))
			o.Size += n.Own
			o.Fresh += n.ownFresh
		}
		for _, k := range n.Kids {
			visit(k, filepath.Join(path, k.Name))
		}
	}
	visit(s.Root, s.Drive)
	if s.Root.Packs > 0 {
		o := get("Project packages")
		o.Size, o.Fresh = s.Root.Packs, s.Root.packsFresh
		for _, a := range s.Artifacts {
			o.roots = append(o.roots, root{a.node, a.Path})
		}
	}
	// A few huge files deserve a name of their own.
	for _, f := range s.Big {
		label, low := "", strings.ToLower(f.Path)
		switch {
		case strings.HasSuffix(low, ".vhdx") && strings.Contains(low, `\docker\`):
			label = "Docker disk"
		case strings.HasSuffix(low, `\ext4.vhdx`):
			label = "Linux (WSL)"
		case s.rel(low) == "hiberfil.sys":
			label = "Hibernation file"
		case s.rel(low) == "pagefile.sys" || s.rel(low) == "swapfile.sys":
			label = "Page file"
		default:
			continue
		}
		dir := filepath.Dir(f.Path)
		for !opens(s.rel(filepath.Dir(dir)), homeRel) {
			dir = filepath.Dir(dir)
		}
		from := loose(dir)
		if !opens(s.rel(dir), homeRel) {
			from = name(dir)
		}
		o, src := get(label), get(from)
		o.Size += f.Size
		src.Size -= f.Size
		if f.fresh {
			o.Fresh += f.Size
			src.Fresh -= f.Size
		}
		o.file = f.Path
	}
	return out
}

func (s *Scan) snapshot(owners map[string]*Owner) *Snapshot {
	n := &Snapshot{At: s.At, Used: s.Used, Seen: s.Root.Size, Owners: map[string]int64{}, Names: map[string]string{}, Folders: map[string]int64{}}
	for k, o := range owners {
		if o.Size >= 1<<20 {
			n.Owners[k], n.Names[k] = o.Size, o.Name
		}
	}
	win := s.rel(filepath.Join(s.Drive, "Windows"))
	var walk func(d *Node, rel string)
	walk = func(d *Node, rel string) {
		if d.Size < folderFloor || rel == win {
			return
		}
		n.Folders[rel] = d.own()
		if d.built {
			return
		}
		for _, k := range d.Kids {
			walk(k, strings.TrimPrefix(rel+`\`+strings.ToLower(k.Name), `\`))
		}
	}
	walk(s.Root, "")
	return n
}

func scansDir() string { return filepath.Join(dataDir(), "scans") }

func scanPrefix(drive string) string { return strings.ToLower(drive[:1]) + "-" }

// keep stores the record of a scan. One a day is enough, so a later scan on
// the same day replaces the earlier one.
func keep(drive string, n *Snapshot) error {
	if err := os.MkdirAll(scansDir(), 0o755); err != nil {
		return err
	}
	name := filepath.Join(scansDir(), scanPrefix(drive)+time.Unix(n.At, 0).Format("2006-01-02")+".json.gz")
	f, err := os.CreateTemp(scansDir(), "new-*")
	if err != nil {
		return err
	}
	z := gzip.NewWriter(f)
	err = errors.Join(json.NewEncoder(z).Encode(n), z.Close(), f.Close())
	if err == nil {
		err = os.Rename(f.Name(), name)
	}
	if err != nil {
		os.Remove(f.Name())
		return err
	}
	thin(drive, time.Unix(n.At, 0))
	return nil
}

// thin keeps daily records for two months and the first of each month for two
// years. It only touches names that keep writes.
func thin(drive string, at time.Time) {
	month := map[string]bool{}
	for _, d := range pastScans(drive) {
		t, _ := time.ParseInLocation("2006-01-02", d, time.Local)
		age := at.Sub(t)
		first := !month[d[:7]]
		month[d[:7]] = true
		if age > 731*24*time.Hour || age > 61*24*time.Hour && !first {
			os.Remove(filepath.Join(scansDir(), scanPrefix(drive)+d+".json.gz"))
		}
	}
}

// pastScans lists the days with a record, oldest first.
func pastScans(drive string) []string {
	out := []string{}
	es, _ := os.ReadDir(scansDir())
	for _, e := range es {
		d, ok := strings.CutPrefix(e.Name(), scanPrefix(drive))
		d, ok2 := strings.CutSuffix(d, ".json.gz")
		if _, err := time.Parse("2006-01-02", d); ok && ok2 && err == nil {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}

func loadScan(drive, day string) (*Snapshot, error) {
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return nil, errors.New("That scan isn’t available")
	}
	f, err := os.Open(filepath.Join(scansDir(), scanPrefix(drive)+day+".json.gz"))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	n := &Snapshot{}
	return n, json.NewDecoder(z).Decode(n)
}

func forgetScans() error {
	es, _ := os.ReadDir(scansDir())
	var errs []error
	for _, e := range es {
		if strings.HasSuffix(e.Name(), ".json.gz") {
			errs = append(errs, os.Remove(filepath.Join(scansDir(), e.Name())))
		}
	}
	return errors.Join(errs...)
}

type Place struct {
	Path string `json:"path"`
	Gain int64  `json:"gain"`
}

type Change struct {
	Key    string           `json:"key"`
	Name   string           `json:"name"`
	Gain   int64            `json:"gain"`
	Size   int64            `json:"size"`
	Places []Place          `json:"places"`
	Clean  map[string]int64 `json:"clean"`
}

type Growth struct {
	First   bool     `json:"first"` // no earlier scan: judged by file dates
	At      int64    `json:"at"`
	Since   int64    `json:"since"`
	Day     string   `json:"day"`
	Then    int64    `json:"then"` // in use at the earlier scan
	Used    int64    `json:"used"`
	Gain    int64    `json:"gain"`
	Cleared int64    `json:"cleared"` // freed by Headroom in between
	FullAt  int64    `json:"fullAt"`  // 0 when there is no honest forecast
	Rows    []Change `json:"rows"`
	Days    []string `json:"days"`
}

// places finds where inside a folder the growth happened: it goes down while
// one subfolder explains most of it, then lists the largest contributors.
func places(r root, gain func(*Node, string) int64) []Place {
	cur, total := r, gain(r.node, r.path)
	for depth := 0; depth < 5; depth++ {
		var best root
		var most int64
		for _, k := range cur.node.Kids {
			if k.built {
				continue
			}
			p := filepath.Join(cur.path, k.Name)
			if g := gain(k, p); g > most {
				best, most = root{k, p}, g
			}
		}
		if best.node == nil || most*10 < total*7 {
			break
		}
		cur = best
	}
	out := []Place{}
	for _, k := range cur.node.Kids {
		p := filepath.Join(cur.path, k.Name)
		if g := gain(k, p); !k.built && g >= max(noteworthy, total/8) {
			out = append(out, Place{p, g})
		}
	}
	if len(out) < 2 {
		return []Place{{cur.path, gain(cur.node, cur.path)}}
	}
	return out
}

// growth compares the current scan with an earlier day, or, without one,
// adds up files created lately. The caller holds a.mu.
func (a *App) growth(day string) (*Growth, error) {
	s := a.scan
	if a.phase != "ready" || s == nil {
		return nil, errors.New("Scan the disk first")
	}
	today := time.Unix(s.At, 0).Format("2006-01-02")
	g := &Growth{At: s.At, Used: s.Used, Rows: []Change{}, Days: []string{}}
	for _, d := range pastScans(s.Drive) {
		if d < today {
			g.Days = append(g.Days, d)
		}
	}
	if day == "" && len(g.Days) > 0 { // the oldest from the last five weeks, else the latest
		day = g.Days[len(g.Days)-1]
		limit := time.Unix(s.At, 0).AddDate(0, 0, -35).Format("2006-01-02")
		for _, d := range g.Days {
			if d >= limit {
				day = d
				break
			}
		}
	}
	owners := s.owners()
	gain := func(n *Node, _ string) int64 { return n.Fresh }
	if day == "" {
		g.First, g.Since = true, s.At-freshDays*86400
		for _, o := range owners {
			g.Gain += o.Fresh
			g.add(a, o, o.Fresh, gain)
		}
	} else {
		old, err := loadScan(s.Drive, day)
		if err != nil {
			return nil, errors.New("That scan’s record can’t be read")
		}
		g.Day, g.Since, g.Then, g.Gain = day, old.At, old.Used, s.Used-old.Used
		gain = func(n *Node, p string) int64 {
			was, ok := old.Folders[s.rel(p)]
			if !ok && n.Size < folderFloor {
				return 0 // too small to have been recorded, so unknown
			}
			return n.own() - was
		}
		for k, o := range owners {
			g.add(a, o, o.Size-old.Owners[k], gain)
		}
		for k, was := range old.Owners {
			if owners[k] == nil {
				g.add(a, &Owner{Key: k, Name: old.Names[k]}, -was, gain)
			}
		}
		if hidden := g.Gain - (s.Root.Size - old.Seen); hidden > 200<<20 || hidden < -200<<20 {
			g.Rows = append(g.Rows, Change{Key: "hidden", Name: "Not visible to Headroom", Gain: hidden, Places: []Place{}, Clean: map[string]int64{}})
		}
		for _, r := range history() {
			if r.At > old.At && r.At < s.At && (r.Drive == s.Drive || r.Drive == "" && s.Drive == systemDrive()) {
				g.Cleared += r.Freed
			}
		}
		// Growth per day, counting what was cleared since: that space filled up again.
		span, free := s.At-old.At, s.Total-s.Used
		if grew := g.Gain + g.Cleared; span >= 3*86400 && grew > noteworthy {
			if left := float64(free) / float64(grew) * float64(span); left < 366*86400 {
				g.FullAt = s.At + int64(left)
			}
		}
	}
	sort.Slice(g.Rows, func(i, j int) bool {
		if g.Rows[i].Gain != g.Rows[j].Gain {
			return g.Rows[i].Gain > g.Rows[j].Gain
		}
		return g.Rows[i].Key < g.Rows[j].Key
	})
	return g, nil
}

func (g *Growth) add(a *App, o *Owner, n int64, gain func(*Node, string) int64) {
	if n < noteworthy && n > -noteworthy {
		return
	}
	c := Change{Key: o.Key, Name: o.Name, Gain: n, Size: max(o.Size, 0), Places: []Place{}, Clean: map[string]int64{}}
	if o.file != "" {
		c.Places = append(c.Places, Place{o.file, n})
	} else if n > 0 {
		for _, r := range o.roots {
			if x := gain(r.node, r.path); x >= noteworthy {
				if r.node.built {
					c.Places = append(c.Places, Place{r.path, x})
				} else {
					c.Places = append(c.Places, places(r, gain)...)
				}
			}
		}
		sort.Slice(c.Places, func(i, j int) bool { return c.Places[i].Gain > c.Places[j].Gain })
		if len(c.Places) > 3 {
			c.Places = c.Places[:3]
		}
	}
	if o.Key == "project packages" {
		c.Clean["project"] = o.Size
	} else {
		for _, r := range o.roots {
			for t, v := range a.cleanable(r.path, r.node.Size) {
				if t != "project" { // credited to the packages group
					c.Clean[t] += v
				}
			}
		}
	}
	g.Rows = append(g.Rows, c)
}
