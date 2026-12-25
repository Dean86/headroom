//go:build windows

package main

import (
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/windows"
)

const (
	attrReparse  = 0x400
	attrSparse   = 0x200
	attrCompress = 0x800
	attrOffline  = 0x1000
	attrRecall   = 0x400000 // cloud placeholder: contents are not on this disk
	bigFile      = 100 << 20
)

// Node is one folder. Files are folded into their folder to keep memory low.
type Node struct {
	Name   string
	Size   int64 // total, after aggregate()
	Own    int64 // files directly inside
	Files  int64
	Latest int64 // newest file change, ignoring rebuildable folders
	Kids   []*Node
	built  bool // a rebuildable folder such as node_modules

	Packs      int64 // rebuildable folders inside
	Fresh      int64 // files created lately, without those folders
	ownFresh   int64
	packsFresh int64
}

type FileHit struct {
	Path     string `json:"path"`
	Size     int64  `json:"size"`
	Modified int64  `json:"modified"`
	fresh    bool
}

type Artifact struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Project  string `json:"project"`
	Kind     string `json:"kind"`
	Size     int64  `json:"size"`
	LastWork int64  `json:"lastWork"`
	node     *Node
	parent   *Node
}

type Scan struct {
	Drive     string
	Root      *Node
	Big       []FileHit
	Artifacts []*Artifact
	Denied    int64
	Seconds   float64
	At        int64 // when the scan finished
	Used      int64 // in use on the drive at that moment
	Total     int64
	since     int64 // files created after this count as fresh
	files     atomic.Int64
	bytes     atomic.Int64
	projects  atomic.Int64
	largest   FileHit // guarded by mu
	stop      atomic.Bool
	mu        sync.Mutex
	sem       chan struct{}
	wg        sync.WaitGroup
}

func attrs(i os.FileInfo) *syscall.Win32FileAttributeData {
	d, _ := i.Sys().(*syscall.Win32FileAttributeData)
	return d
}

func isReparse(i os.FileInfo) bool {
	d := attrs(i)
	return d != nil && d.FileAttributes&attrReparse != 0
}

// isLink reports whether path itself is a link, junction or mount point. It
// asks Windows for the reparse tag, because Go versions differ in how they
// report junctions. OneDrive folders have a tag too, but aren't links.
func isLink(path string) (bool, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	var d windows.Win32finddata
	h, err := windows.FindFirstFile(p, &d)
	if err != nil {
		return false, err
	}
	windows.FindClose(h)
	const surrogate = 0x20000000 // the tag stands for another place
	return d.FileAttributes&attrReparse != 0 && d.Reserved0&surrogate != 0, nil
}

// sizeOnDisk returns what a file really occupies, for the cases where that is
// far from its logical length: cloud placeholders, sparse and compressed files.
func sizeOnDisk(path string, i os.FileInfo) int64 {
	d := attrs(i)
	if d == nil {
		return i.Size()
	}
	if d.FileAttributes&(attrRecall|attrOffline) != 0 {
		return 0
	}
	if d.FileAttributes&(attrSparse|attrCompress) != 0 {
		if n, ok := compressedSize(path); ok {
			return n
		}
	}
	return i.Size()
}

func readDir(path string) ([]os.DirEntry, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.ReadDir(-1)
}

func NewScan(drive string) *Scan {
	return &Scan{Drive: drive, Root: &Node{Name: drive}, since: now() - freshDays*86400, sem: make(chan struct{}, runtime.NumCPU()*2)}
}

func (s *Scan) Run() {
	start := time.Now()
	s.walk(s.Root, s.Drive, false)
	s.wg.Wait()
	aggregate(s.Root)
	for _, a := range s.Artifacts {
		a.Size, a.LastWork = a.node.Size, a.parent.Latest
	}
	sort.Slice(s.Artifacts, func(i, j int) bool { return s.Artifacts[i].Size > s.Artifacts[j].Size })
	kept := s.Artifacts[:0]
	for _, a := range s.Artifacts {
		if a.Size >= 5<<20 {
			kept = append(kept, a)
		}
	}
	s.Artifacts = kept
	sort.Slice(s.Big, func(i, j int) bool { return s.Big[i].Size > s.Big[j].Size })
	s.Seconds = time.Since(start).Seconds()
	free, total := diskSpace(s.Drive)
	s.At, s.Used, s.Total = now(), total-free, total
}

func (s *Scan) walk(n *Node, path string, inArtifact bool) {
	if s.stop.Load() {
		return
	}
	entries, err := readDir(path)
	if err != nil {
		atomic.AddInt64(&s.Denied, 1)
	}
	var names map[string]bool
	if !inArtifact {
		names = make(map[string]bool, len(entries))
		for _, e := range entries {
			names[strings.ToLower(e.Name())] = true
		}
	}
	var files, bytes, fresh int64
	for _, e := range entries {
		info, err := e.Info()
		if err != nil {
			continue
		}
		full := filepath.Join(path, e.Name())
		if isReparse(info) {
			if link, err := isLink(full); link || err != nil {
				continue // junctions and links: counted where the data really lives
			}
		}
		if d := attrs(info); d != nil && d.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0 {
			k := &Node{Name: e.Name()}
			n.Kids = append(n.Kids, k)
			child := inArtifact
			if !inArtifact {
				if kind := artifactKind(full, names); kind != "" {
					child, k.built = true, true
					s.mu.Lock()
					s.Artifacts = append(s.Artifacts, &Artifact{Path: full, Project: path, Kind: kind, node: k, parent: n})
					s.mu.Unlock()
					s.projects.Add(1)
				}
			}
			select {
			case s.sem <- struct{}{}:
				s.wg.Add(1)
				go func() {
					defer func() { <-s.sem; s.wg.Done() }()
					s.walk(k, full, child)
				}()
			default:
				s.walk(k, full, child)
			}
			continue
		}
		size := sizeOnDisk(full, info)
		files++
		bytes += size
		isFresh := false
		if d := attrs(info); d != nil && d.CreationTime.Nanoseconds()/1e9 >= s.since {
			isFresh = true
			fresh += size
		}
		if t := info.ModTime().Unix(); t > n.Latest {
			n.Latest = t
		}
		if size >= bigFile {
			s.mu.Lock()
			hit := FileHit{full, size, info.ModTime().Unix(), isFresh}
			s.Big = append(s.Big, hit)
			if size > s.largest.Size {
				s.largest = hit
			}
			s.mu.Unlock()
		}
	}
	n.Own, n.Files, n.ownFresh = bytes, files, fresh
	s.files.Add(files)
	s.bytes.Add(bytes)
}

func aggregate(n *Node) {
	n.Size, n.Fresh = n.Own, n.ownFresh
	for _, k := range n.Kids {
		aggregate(k)
		n.Size += k.Size
		n.Files += k.Files
		if k.built {
			n.Packs += k.Size
			n.packsFresh += k.Fresh
		} else {
			n.Packs += k.Packs
			n.Fresh += k.Fresh
			n.packsFresh += k.packsFresh
		}
		if !k.built && !strings.EqualFold(k.Name, ".git") && k.Latest > n.Latest {
			n.Latest = k.Latest
		}
	}
	sort.Slice(n.Kids, func(i, j int) bool { return n.Kids[i].Size > n.Kids[j].Size })
}

func (s *Scan) find(path string) *Node {
	rel := strings.Trim(strings.TrimPrefix(strings.ToLower(path), strings.ToLower(s.Drive)), `\`)
	n := s.Root
	if rel == "" {
		return n
	}
next:
	for _, part := range strings.Split(rel, `\`) {
		for _, k := range n.Kids {
			if strings.EqualFold(k.Name, part) {
				n = k
				continue next
			}
		}
		return nil
	}
	return n
}

func (s *Scan) sizeOf(path string) int64 {
	if n := s.find(path); n != nil {
		return n.Size
	}
	return 0
}
