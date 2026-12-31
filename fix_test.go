//go:build windows

package main

import (
	"regexp"
	"testing"
)

// Every button on the page must lead to a known task or link, and every
// administrator task must say what it does before it runs.
func TestPageTasksExist(t *testing.T) {
	find := func(re string) map[string]bool {
		out := map[string]bool{}
		for _, m := range regexp.MustCompile(re).FindAllStringSubmatch(page, -1) {
			out[m[1]] = true
		}
		if len(out) == 0 {
			t.Fatalf("nothing on the page matches %s", re)
		}
		return out
	}
	for id := range find(`\badmin\('(\w+)'`) {
		if adminTasks[id] == "" {
			t.Errorf("unknown administrator task %q", id)
		}
		if !regexp.MustCompile(`[{,]` + id + `:'`).MatchString(page) {
			t.Errorf("%q has no explanation", id)
		}
	}
	for id := range find(`\btask\('(\w+)'`) {
		if userTasks[id] == nil {
			t.Errorf("unknown task %q", id)
		}
	}
	for id := range find(`\b(?:open|b)\('(\w+)','`) {
		if links[id] == "" {
			t.Errorf("unknown link %q", id)
		}
	}
	if adminTask("repairWindows & del") == nil || userTask("cmd") == nil {
		t.Error("an unknown task was accepted")
	}
}
