//go:build windows

package main

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Rule describes one thing that can be cleaned. Paths are fixed, documented
// cache locations; nothing here is guessed from a folder's name or size.
type Rule struct {
	ID    string
	Name  string
	Tier  string // safe | rebuild | choice
	What  string
	After string
	Procs []string // programs that must be closed first
	Globs []string
	// MinAge > 0 judges each top-level item as a whole: it goes only when
	// everything inside it is older than this.
	MinAge time.Duration
	// Whole removes the matched folders themselves instead of emptying them.
	Whole bool
	Pick  func([]string) []string
	// Drive limits the rule to folders on one drive.
	Drive string
}

// rulesOn is what can be cleaned on one drive. Caches can be moved to another
// drive, so each rule looks where its folders really are.
func rulesOn(drive string) []Rule {
	rs := rules()
	for i := range rs {
		rs[i].Drive = drive
	}
	return rs
}

func home() string  { h, _ := os.UserHomeDir(); return filepath.Clean(h) }
func local() string { return filepath.Join(home(), "AppData", "Local") }
func roam() string  { return filepath.Join(home(), "AppData", "Roaming") }

func chromium(base string) []string {
	var out []string
	for _, p := range []string{"Default", "Profile *"} {
		for _, c := range []string{"Cache", "Code Cache", "GPUCache", "DawnGraphiteCache", "DawnWebGPUCache"} {
			out = append(out, filepath.Join(base, p, c))
		}
	}
	return append(out, filepath.Join(base, "ShaderCache"), filepath.Join(base, "GrShaderCache"))
}

func electron(base string) []string {
	return []string{filepath.Join(base, "Cache"), filepath.Join(base, "Code Cache"), filepath.Join(base, "GPUCache"), filepath.Join(base, "CachedData")}
}

func rules() []Rule {
	l, r, h := local(), roam(), home()
	j := filepath.Join
	return []Rule{
		{ID: "temp", Name: "Old temporary files", Tier: "safe", MinAge: 3 * 24 * time.Hour,
			What: "Leftovers in your Temp folder where nothing has changed for three days.", After: "Your programs keep working. Files still in use are skipped.",
			Globs: []string{j(l, "Temp")}},
		{ID: "crash", Name: "Crash dumps", Tier: "safe", What: "Memory snapshots saved when programs crashed.",
			After: "You lose the details of past crashes, which only matter if you are investigating one.", Globs: []string{j(l, "CrashDumps")}},
		{ID: "chrome", Name: "Chrome cache", Tier: "safe", Procs: []string{"chrome.exe"}, What: "Saved copies of web pages and scripts. Not history, passwords or logins.",
			After: "Sites load slightly slower on the first visit.", Globs: chromium(j(l, "Google", "Chrome", "User Data"))},
		{ID: "edge", Name: "Edge cache", Tier: "safe", Procs: []string{"msedge.exe"}, What: "Saved copies of web pages and scripts. Not history, passwords or logins.",
			After: "Sites load slightly slower on the first visit.", Globs: chromium(j(l, "Microsoft", "Edge", "User Data"))},
		{ID: "vscode", Name: "VS Code cache", Tier: "safe", Procs: []string{"Code.exe"}, What: "Compiled scripts and installers of extensions you already have. Not settings or extensions.",
			After: "The next start is a little slower.", Globs: append(electron(j(r, "Code")), j(r, "Code", "CachedExtensionVSIXs"))},
		{ID: "cursor", Name: "Cursor cache", Tier: "safe", Procs: []string{"Cursor.exe"}, What: "Compiled scripts and extension installers. Not settings or chats.",
			After: "The next start is a little slower.", Globs: append(electron(j(r, "Cursor")), j(r, "Cursor", "CachedExtensionVSIXs"))},
		{ID: "discord", Name: "Discord cache", Tier: "safe", Procs: []string{"Discord.exe"}, What: "Saved images and media.",
			After: "Media downloads again when you scroll to it.", Globs: electron(j(r, "discord"))},

		{ID: "yarn", Name: "Yarn cache", Tier: "rebuild", What: "Downloaded JavaScript packages.", After: "Packages download again on the next install.",
			Globs: []string{j(l, "Yarn", "Cache"), j(l, "Yarn", "Berry", "cache")}},
		{ID: "npm", Name: "npm cache", Tier: "rebuild", What: "Downloaded JavaScript packages.", After: "Packages download again on the next install.",
			Globs: []string{j(l, "npm-cache", "_cacache"), j(l, "npm-cache", "_npx")}},
		{ID: "pip", Name: "pip cache", Tier: "rebuild", What: "Downloaded Python packages.", After: "Packages download again on the next install.",
			Globs: []string{j(l, "pip", "cache")}},
		{ID: "uv", Name: "uv cache", Tier: "rebuild", Procs: []string{"uv.exe"}, What: "Downloaded Python packages.", After: "Packages download again on the next install.",
			Globs: []string{j(l, "uv", "cache")}},
		{ID: "gobuild", Name: "Go build cache", Tier: "rebuild", Procs: []string{"go.exe"}, What: "Compiled Go packages.", After: "The next Go build takes longer.",
			Globs: []string{j(l, "go-build")}},
		{ID: "gomod", Name: "Go module cache", Tier: "rebuild", Procs: []string{"go.exe", "gopls.exe"}, What: "Downloaded Go modules.", After: "Modules download again on the next build.",
			Globs: []string{j(h, "go", "pkg", "mod")}},
		{ID: "gradle", Name: "Gradle caches", Tier: "rebuild", Procs: []string{"java.exe", "studio64.exe", "idea64.exe"}, What: "Android and Java build dependencies.", After: "The next build downloads them again and takes longer.",
			Globs: []string{j(h, ".gradle", "caches")}},
		{ID: "cypress", Name: "Cypress browsers", Tier: "rebuild", Procs: []string{"Cypress.exe"}, What: "Test runner versions downloaded by Cypress.", After: "Run “npx cypress install” in a project before its next test run.",
			Globs: []string{j(l, "Cypress", "Cache")}},
		{ID: "chromeai", Name: "Chrome’s built-in AI model", Tier: "rebuild", Procs: []string{"chrome.exe"}, What: "A language model Chrome downloads in the background for its writing features.",
			After: "Chrome may download it again unless you turn off on-device AI in its settings.", Globs: []string{j(l, "Google", "Chrome", "User Data", "OptGuideOnDeviceModel")}},

		{ID: "capcut", Name: "Older CapCut versions", Tier: "choice", Procs: []string{"CapCut.exe"}, Whole: true, What: "Full copies of earlier versions left behind by updates. The newest one stays.",
			After: "You can’t roll back to an earlier version. Projects are not touched.", Globs: []string{j(l, "CapCut", "Apps", "*")}, Pick: allButNewest},
	}
}

// allButNewest keeps the highest version and returns the rest. Anything not
// named like a version is ignored.
func allButNewest(paths []string) []string {
	var v []string
	for _, p := range paths {
		if version(filepath.Base(p)) != nil {
			v = append(v, p)
		}
	}
	sort.Slice(v, func(i, j int) bool { return less(version(filepath.Base(v[i])), version(filepath.Base(v[j]))) })
	if len(v) < 2 {
		return nil
	}
	return v[:len(v)-1]
}

func version(s string) []int {
	parts := strings.Split(s, ".")
	if len(parts) < 3 {
		return nil
	}
	var out []int
	for _, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil {
			return nil
		}
		out = append(out, n)
	}
	return out
}

func less(a, b []int) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return len(a) < len(b)
}

func (r Rule) targets() []string {
	var out []string
	for _, g := range r.Globs {
		m, _ := filepath.Glob(g)
		for _, p := range m {
			if i, err := os.Lstat(p); err == nil && i.IsDir() {
				out = append(out, p)
			}
		}
	}
	if r.Pick != nil {
		out = r.Pick(out)
	}
	if r.Drive != "" {
		here := out[:0:0]
		for _, p := range out {
			if strings.HasPrefix(strings.ToLower(p), strings.ToLower(r.Drive)) {
				here = append(here, p)
			}
		}
		out = here
	}
	return out
}

// artifactKind says whether a folder can be rebuilt from its project. It needs
// proof beside it (a manifest), so an unrelated folder called "target" is safe.
func artifactKind(full string, siblings map[string]bool) string {
	low := strings.ToLower(full)
	for _, skip := range []string{`\appdata\`, `\program files`, `\windows\`, `\programdata\`, `\$recycle.bin\`, `\.vscode\`, `\.cursor\`, `\.nvm\`, `\go\pkg\`, `\.cargo\`, `\.rustup\`} {
		if strings.Contains(low, skip) {
			return ""
		}
	}
	switch filepath.Base(low) {
	case "node_modules":
		if siblings["package.json"] {
			return "node_modules"
		}
	case ".next":
		if siblings["package.json"] {
			return "Next.js build"
		}
	case "target":
		if siblings["cargo.toml"] {
			return "Rust build"
		}
		if siblings["pom.xml"] {
			return "Maven build"
		}
	case "venv", ".venv":
		if siblings["requirements.txt"] || siblings["pyproject.toml"] {
			if _, err := os.Stat(filepath.Join(full, "pyvenv.cfg")); err == nil {
				return "Python environment"
			}
		}
	}
	return ""
}
