package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Exercise routed requests with a simulated authenticated fnOS gateway. No
// account, NAS or model network access is needed for this suite.
func chatRequest(t *testing.T, a *console, uid, method, route string, body any, want int) []byte {
	t.Helper()
	text := ""
	if method != "GET" {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		text = actionBody(t, publicPage, a.guard.token(uid, publicPage, pageSlot(time.Now())), string(raw))
	}
	r := forwarded(method, route, text)
	r.Header.Set("X-Trim-Userid", uid)
	w := httptest.NewRecorder()
	a.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s: HTTP %d (expected %d)", method, route, w.Code, want)
	}
	if strings.Contains(w.Body.String(), "codexThread") || strings.Contains(w.Body.String(), "test-hidden-thread") {
		t.Fatal("protocol id exposed")
	}
	return w.Body.Bytes()
}
func decodeView(t *testing.T, data []byte) chatView {
	t.Helper()
	var x chatView
	if err := json.Unmarshal(data, &x); err != nil || !chatHandle.MatchString(x.ID) {
		t.Fatal("bad chat response")
	}
	return x
}
func newChatConsole(t *testing.T) *console {
	a := fixtureConsole(t)
	t.Cleanup(a.chats.stopAll)
	bin := filepath.Join(a.data, "runtime", release, "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	return a
}
func waitDone(t *testing.T, a *console, uid string) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for a.chats.active(uid) != "" {
		if time.Now().After(until) {
			t.Fatal("chat did not finish")
		}
		time.Sleep(5 * time.Millisecond)
	}
}
func TestChatContinuity(t *testing.T) {
	a := newChatConsole(t)
	const uid = "1000"
	var calls int
	a.chats.run = func(ctx context.Context, home, rt, cwd, thread, prompt string, writable bool, emit func(string, string)) error {
		calls++
		if cwd != filepath.Join(a.data, "users", uid, "workspaces", "demo") || rt != filepath.Join(a.data, "runtime", release) || home != filepath.Join(a.data, "users", uid, "home") {
			return errors.New("wrong directory")
		}
		if calls == 1 && (writable || thread != "" || len(prompt) < 4096) {
			return errors.New("unexpected initial turn")
		}
		if calls == 2 && (!writable || thread != "test-hidden-thread" || prompt != "继续") {
			return errors.New("resume mismatch")
		}
		emit("thread", "test-hidden-thread")
		emit("status", "处理中")
		emit("delta", "已")
		emit("delta", "回复")
		return nil
	}
	chatRequest(t, a, uid, "POST", "workspaces", map[string]string{"name": "demo"}, 201)
	first := decodeView(t, chatRequest(t, a, uid, "POST", "chat", map[string]any{"workspace": "demo", "prompt": strings.Repeat("你好\n", 1200)}, 202))
	waitDone(t, a, uid)
	route := "chat?id=" + first.ID
	x := decodeView(t, chatRequest(t, a, uid, "GET", route, nil, 200))
	if x.Running || x.Error != "" || len(x.Messages) != 2 || x.Messages[1].Text != "已回复" {
		t.Fatalf("first response: %s", x.Error)
	}
	if err := os.Chmod(filepath.Join(a.data, "users", uid, "workspaces", "demo"), 0700); err != nil {
		t.Fatal(err)
	}
	// Reconstruct the service; a fresh proof and the same private store resume the thread.
	b := &console{ctx: context.Background(), data: a.data}
	t.Cleanup(b.chats.stopAll)
	b.chats.run = a.chats.run
	var list struct{ Chats []chatSummary }
	if json.Unmarshal(chatRequest(t, b, uid, "GET", "chats", nil, 200), &list) != nil || len(list.Chats) != 1 || list.Chats[0].ID != x.ID || list.Chats[0].Running || list.Chats[0].Workspace != "demo" {
		t.Fatal("missing history")
	}
	chatRequest(t, b, "1001", "GET", route, nil, 404)
	chatRequest(t, b, "1001", "DELETE", "chat", map[string]string{"id": x.ID}, 404)
	req := map[string]any{"workspace": "default", "id": x.ID, "rev": x.Rev, "prompt": "继续", "writable": true}
	chatRequest(t, b, uid, "POST", "chat", req, 409)
	req["workspace"] = "demo"
	chatRequest(t, b, uid, "POST", "chat", req, 202)
	waitDone(t, b, uid)
	y := decodeView(t, chatRequest(t, b, uid, "GET", route, nil, 200))
	if y.Error != "" || len(y.Messages) != 4 || calls != 2 || y.Messages[3].Text != "已回复" {
		t.Fatalf("resume: %s", y.Error)
	}
	chatRequest(t, b, uid, "POST", "chat", req, 409) // stale tab
	chatRequest(t, b, uid, "DELETE", "chat", map[string]string{"id": y.ID}, 200)
	chatRequest(t, b, uid, "GET", route, nil, 404)
}

func TestChatPollingAndCancellation(t *testing.T) {
	a := newChatConsole(t)
	const uid = "1101"
	started := make(chan struct{})
	a.chats.run = func(ctx context.Context, _, _, _, _, _ string, _ bool, emit func(string, string)) error {
		emit("thread", "test-hidden-thread")
		emit("delta", "第一部分")
		close(started)
		<-ctx.Done()
		return ctx.Err()
	}
	req := map[string]string{"workspace": "default", "prompt": "模拟请求"}
	rec := decodeView(t, chatRequest(t, a, uid, "POST", "chat", req, 202))
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout")
	}
	if !rec.Running || a.chats.active(uid) != rec.ID {
		t.Fatal("no active chat")
	}
	mid := decodeView(t, chatRequest(t, a, uid, "GET", "chat?id="+rec.ID, nil, 200))
	if len(mid.Messages) != 2 || mid.Messages[1].Text != "第一部分" || !mid.Running {
		t.Fatal("no partial message")
	}
	partial := chatRequest(t, a, uid, "GET", "chat?id="+rec.ID+"&count=2&rev=1", nil, 200)
	var update struct {
		Partial bool
		Last    chatMessage
		Rev     int64
	}
	if json.Unmarshal(partial, &update) != nil || !update.Partial || update.Last.Text != "第一部分" || update.Rev != mid.Rev || strings.Contains(string(partial), `"messages"`) {
		t.Fatal("invalid incremental response")
	}
	if got := chatRequest(t, a, uid, "GET", "chat?id="+rec.ID+"&count=2&rev=3", nil, 200); !strings.Contains(string(got), `"unchanged":true`) {
		t.Fatal("unchanged poll returned transcript")
	}
	chatRequest(t, a, uid, "POST", "chat", req, 409)
	target := map[string]string{"id": rec.ID}
	chatRequest(t, a, uid, "DELETE", "chat", target, 409)
	chatRequest(t, a, "1102", "POST", "chat/stop", target, 409)
	chatRequest(t, a, uid, "POST", "chat/stop", target, 200)
	waitDone(t, a, uid)
	last := decodeView(t, chatRequest(t, a, uid, "GET", "chat?id="+rec.ID, nil, 200))
	if last.Running || !strings.Contains(last.Error, "已停止") || last.Messages[1].Text != "第一部分" {
		t.Fatal("cancel lost partial reply")
	}
	p := filepath.Join(a.data, "users", uid, "chats", rec.ID+".json")
	if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("bad history file mode")
	}
}
func TestChatAndProjectAccess(t *testing.T) {
	a := newChatConsole(t)
	t.Setenv("TRIM_API_TOKEN", "")
	const uid = "1000"
	for _, p := range []string{"studio.css", "studio.js", "vendor/trim.js"} {
		r := httptest.NewRequest("GET", "http://localhost"+prefix+"/static/"+p+"?v=1.2.0", nil)
		r.Header.Set("X-Trim-Userid", uid)
		r.Header.Set("X-Trim-Isadmin", "true")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 200 || w.Body.Len() < 500 {
			t.Fatalf("missing asset: %s", p)
		}
	}
	chatRequest(t, a, uid, "GET", "roots", nil, 503)
	for _, path := range []string{"/etc", "/vol1/1000/项目"} {
		chatRequest(t, a, uid, "POST", "paths", map[string]string{"path": path}, 403)
		chatRequest(t, a, uid, "POST", "chat", map[string]string{"workspace": path, "prompt": "hello"}, 403)
		chatRequest(t, a, uid, "POST", "session", map[string]string{"mode": "codex", "workspace": path}, 403)
	}
	home, root, err := a.userPaths(uid)
	if err != nil {
		t.Fatal(err)
	}
	const name = "/vol1/1000/我的 项目"
	if err = writePrivateJSON(bookmarkFile(home), []string{name}); err != nil {
		t.Fatal(err)
	}
	if _, err := workspaceDir(context.Background(), uid, home, root, name, false); err == nil {
		t.Fatal("stale bookmark counted as authorization")
	}
	for _, other := range []string{uid, "1102"} {
		var data struct{ Workspaces []string }
		if err = json.Unmarshal(chatRequest(t, a, other, "GET", "state", nil, 200), &data); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(strings.Join(data.Workspaces, "|"), name) != (other == uid) {
			t.Fatal("bookmark isolation")
		}
	}
	chatRequest(t, a, uid, "DELETE", "paths", map[string]string{"path": name}, 200)
	if p, err := readBookmarks(home); err != nil || len(p) != 0 {
		t.Fatal("remove bookmark")
	}
	chatRequest(t, a, uid, "POST", "chat", map[string]string{"workspace": "default", "prompt": strings.Repeat("a", 32769)}, 400)
	chatRequest(t, a, uid, "POST", "chat", map[string]string{"workspace": "default", "prompt": "test", "threadId": "other"}, 400)
	for _, route := range []string{"paths", "chat", "chat/stop"} {
		r := forwarded("POST", route, `{}`)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("missing guard on %s", route)
		}
	}
}
