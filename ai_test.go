//go:build windows

package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

const fakeKey = "sk-ant-test-not-a-real-key"

func testAI(t *testing.T, h http.HandlerFunc) *AI {
	t.Helper()
	t.Setenv("USERPROFILE", tmp(t))
	srv := httptest.NewServer(h)
	ai := newAI()
	ai.target = "Headroom/test " + t.Name()
	ai.opts = []option.RequestOption{option.WithBaseURL(srv.URL), option.WithMaxRetries(0)}
	t.Cleanup(func() { srv.Close(); _ = deleteSecret(ai.target) })
	return ai
}

func wait(t *testing.T, ai *AI) aiJob {
	t.Helper()
	for i := 0; i < 200; i++ {
		ai.mu.Lock()
		j := ai.job
		ai.mu.Unlock()
		if j != nil && j.State != "working" {
			return *j
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("no answer")
	return aiJob{}
}

func reply(w http.ResponseWriter, code int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_, _ = io.WriteString(w, body)
}

func message(stop, text string) string {
	b, _ := json.Marshal(map[string]any{"id": "msg_1", "type": "message", "role": "assistant", "model": bestModel, "stop_reason": stop,
		"content": []any{map[string]any{"type": "text", "text": text}}, "usage": map[string]any{"input_tokens": 1, "output_tokens": 1}})
	return string(b)
}

func TestKeyIsStoredOnlyWhenItWorksAndNeverShown(t *testing.T) {
	ok := false
	ai := testAI(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fakeKey {
			t.Error("wrong key sent")
		}
		if !ok {
			reply(w, 401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
			return
		}
		reply(w, 200, `{"id":"claude-opus-5-6","type":"model","display_name":"x","created_at":"2026-01-01T00:00:00Z"}`)
	})
	t.Setenv("ANTHROPIC_API_KEY", "key-from-elsewhere")
	if err := ai.setKey(fakeKey); err != nil {
		t.Fatal(err)
	}
	if j := wait(t, ai); j.State != "error" || !strings.Contains(j.Error, "doesn’t work") {
		t.Fatal(j)
	}
	if _, err := readSecret(ai.target); err == nil {
		t.Fatal("a rejected key was stored")
	}
	ok = true
	_ = ai.setKey(fakeKey)
	if j := wait(t, ai); j.State != "done" {
		t.Fatal(j)
	}
	if k, _ := readSecret(ai.target); k != fakeKey {
		t.Fatal("key not stored")
	}
	b, _ := json.Marshal(ai.state())
	if strings.Contains(string(b), fakeKey) || !strings.Contains(string(b), `"on":true`) {
		t.Fatal(string(b))
	}
	if f, _ := os.ReadFile(aiFile()); strings.Contains(string(f), fakeKey) {
		t.Fatal("key written to a plain file")
	}
	if err := ai.forget(); err != nil {
		t.Fatal(err)
	}
	if _, err := readSecret(ai.target); err == nil {
		t.Fatal("key still there")
	}
}

func TestExplainSendsOnlyThePreview(t *testing.T) {
	var body string
	calls := 0
	ai := testAI(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		reply(w, 200, message("end_turn", `{"what":"A cache.","remove":"It comes back.","sure":"fairly","why":"Known name."}`))
	})
	if err := ai.explain(`C:\x`, "Folder: x"); err == nil || calls != 0 {
		t.Fatal("asked while turned off")
	}
	_ = writeSecret(ai.target, fakeKey)
	_ = ai.configure(`{"on":true}`)
	if err := ai.explain(`C:\x`, "Folder: x"); err != nil {
		t.Fatal(err)
	}
	j := wait(t, ai)
	if j.State != "done" || j.Answer == nil || j.Answer.Sure != "fairly" {
		t.Fatalf("%+v", j)
	}
	for _, want := range []string{`"claude-opus-5-6"`, `Folder: x`, `"effort":"low"`, `"fallbacks":"default"`, `json_schema`} {
		if !strings.Contains(body, want) {
			t.Error("missing", want, body)
		}
	}
	_ = ai.explain(`C:\x`, "Folder: x")
	wait(t, ai)
	if calls != 1 {
		t.Error("a repeated question was paid for twice")
	}
	_ = ai.configure(`{"on":true,"cheap":true}`)
	_ = ai.explain(`C:\x`, "Folder: x")
	wait(t, ai)
	if calls != 2 || !strings.Contains(body, `"claude-haiku-5-5"`) || strings.Contains(body, "fallbacks") {
		t.Error("cheaper model", calls, body)
	}
}

func TestBadAnswersBecomeClearErrors(t *testing.T) {
	code, out := 200, ""
	ai := testAI(t, func(w http.ResponseWriter, r *http.Request) { reply(w, code, out) })
	_ = writeSecret(ai.target, fakeKey)
	_ = ai.configure(`{"on":true}`)
	for i, c := range []struct {
		code      int
		out, want string
	}{
		{200, message("refusal", ""), "declined"},
		{200, message("max_tokens", `{"what":`), "usable"},
		{200, message("schema_enforcement_failed", `{"what":"a","remove":"b","sure":"sure","why":""}`), "usable"},
		{200, message("end_turn", `not json`), "usable"},
		{400, `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low"}}`, "no credit"},
		{429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow"}}`, "Wait a minute"},
		{529, `{"type":"error","error":{"type":"overloaded_error","message":"busy"}}`, "busy"},
	} {
		code, out = c.code, c.out
		if err := ai.explain(`C:\x`, "n"+itoa(i)); err != nil {
			t.Fatal(err)
		}
		if j := wait(t, ai); j.State != "error" || !strings.Contains(j.Error, c.want) || strings.Contains(j.Error, fakeKey) {
			t.Errorf("%d: %+v", i, j)
		}
	}
	ai.opts = []option.RequestOption{option.WithBaseURL("http://127.0.0.1:1"), option.WithMaxRetries(0)}
	_ = ai.explain(`C:\x`, "offline")
	if j := wait(t, ai); !strings.Contains(j.Error, "internet") {
		t.Error(j.Error)
	}
}

func TestDescriptionHidesNamesAndContents(t *testing.T) {
	root := tmp(t)
	home := filepath.Join(root, "Marianne")
	t.Setenv("USERPROFILE", home)
	t.Setenv("USERNAME", "marianne")
	put(t, filepath.Join(home, "App", "marianne-backup", "secret-file-name.txt"), 3<<20)
	put(t, filepath.Join(home, "App", "Cache", "y"), 2<<20)
	s := NewScan(root)
	s.Run()
	a := &App{phase: "ready", scan: s}
	d, err := a.describeFolder(filepath.Join(home, "App"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(d), "marianne") || strings.Contains(d, "secret-file-name") || !strings.Contains(d, "Cache, 2 MB") {
		t.Fatal(d)
	}
	if got := anonymous(`C:\Users\Someone Else\AppData\Local`); got != `C:\Users\[user]\AppData\Local` {
		t.Fatal(got)
	}
	if got := anonymous(`C:\Users\Public\x`); got != `C:\Users\Public\x` {
		t.Fatal(got)
	}
}

func TestAdviceStaysInsideTheList(t *testing.T) {
	var body string
	ai := testAI(t, func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		reply(w, 200, message("end_turn", `{"summary":"Mostly caches.","steps":[{"n":1,"verdict":"clear","why":"a"},{"n":1,"verdict":"clear","why":"again"},{"n":2,"verdict":"clear","why":"b"},{"n":3,"verdict":"clear","why":"c"},{"n":4,"verdict":"clear","why":"d"},{"n":99,"verdict":"clear","why":"x"},{"n":0,"verdict":"clear","why":"x"}]}`))
	})
	a := &App{ai: ai}
	home := "/home/marianne"
	a.linux.look = &Look{Home: home, Used: 5 << 30, Items: []LinuxItem{{ID: "npm", Size: 4 << 30}, {ID: "tmp", Size: 1 << 30}, {ID: "uv", Held: 1}},
		Folders: []LinuxFile{{Path: home + "/photos of marianne", Size: 2 << 30}}, Files: []LinuxFile{{Path: home + "/secret-file.txt", Size: 1 << 30}}}
	if _, err := a.call("aiAdvice", "linux"); err == nil {
		t.Fatal("asked while turned off")
	}
	_ = writeSecret(ai.target, fakeKey)
	_ = ai.configure(`{"on":true}`)
	if _, err := a.call("aiAdvice", "linux"); err != nil {
		t.Fatal(err)
	}
	j := wait(t, ai)
	if j.State != "done" || len(j.Advice.Steps) != 4 {
		t.Fatalf("%+v", j)
	}
	// Gone for good, in use and only to look at can never be called good to clear.
	for i, want := range []string{"clear", "check", "check", "check"} {
		if s := j.Advice.Steps[i]; s.Verdict != want {
			t.Errorf("%s: %s", s.Name, s.Verdict)
		}
	}
	if s := j.Advice.Steps[3]; s.ID != "" || s.Path != home+"/photos of marianne" {
		t.Errorf("%+v", s)
	}
	preview, _ := a.call("aiAdvicePreview", "linux")
	if strings.Contains(body, "marianne") || strings.Contains(body, "secret-file") || preview != j.Sent {
		t.Fatal(body, preview)
	}
	ai.dropAdvice("linux")
	if len(ai.advice) != 0 || ai.job != nil {
		t.Fatal("kept advice about an old scan")
	}
}

func TestStandouts(t *testing.T) {
	g := int64(1) << 30
	n := func(name string, size int64, k ...*Node) *Node { return &Node{Name: name, Size: size, Kids: k} }
	s := &Scan{Drive: `C:\`, Root: n(`C:\`, 90*g, n("Windows", 20*g, n("WinSxS", 15*g)), n("Games", 25*g, n("One", 22*g, n("data", 21*g))), n("vm", 30*g), n("dev", 14*g, n("app", 14*g, n("node_modules", 9*g), n("video", 4*g))))}
	got := s.standouts(map[string]int64{`C:\dev\app\node_modules`: 9 * g, `C:\vm\disk.vhdx`: 30 * g})
	if len(got) != 2 || got[0].Path != `C:\Games\One\data` || got[1].Path != `C:\dev\app\video` {
		t.Fatalf("%+v", got)
	}
}
