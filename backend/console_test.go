package main

import (
	"context"
	"crypto/sha512"
	"encoding/hex"
	"github.com/gorilla/websocket"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestGateway(t *testing.T) {
	root := t.TempDir()
	if err := privateDir(filepath.Join(root, "users")); err != nil {
		t.Fatal(err)
	}
	a := &console{ctx: context.Background(), data: root, assets: "../app/ui/console"}
	for _, test := range []struct {
		path, method, body, admin, origin string
		code                              int
	}{
		{"/api/state", "GET", "", "false", "", 403}, {"/api/state", "GET", "", "true", "", 200}, {"/", "GET", "", "true", "", 200},
		{"/api/workspaces", "POST", `{"name":"one"}`, "true", "https://other.test", 403},
		{"/api/workspaces", "POST", `{"name":"one"}`, "true", "https://nas.test", 201},
		{"/api/session", "POST", `{"mode":"codex","workspace":"one"}`, "true", "https://nas.test", 409},
	} {
		body := test.body
		if test.method == "POST" {
			body = actionBody(t, "https://nas.test", a.guard.token("1000", "https://nas.test", pageSlot(time.Now())), test.body)
		}
		r := httptest.NewRequest(test.method, "https://nas.test"+prefix+test.path, strings.NewReader(body))
		r.Header.Set("X-Trim-Isadmin", test.admin)
		r.Header.Set("X-Trim-Userid", "1000")
		r.Header.Set("X-Codex-Request", "1")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Origin", test.origin)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != test.code {
			t.Errorf("%s: %d %s", test.path, w.Code, w.Body.String())
		}
	}
}
func TestPTY(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "bin"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "bin/codex"), []byte("#!/bin/sh\nprintf 'fixture-ready\\n'; read answer; printf 'received:%s\\n' \"$answer\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	s, err := newSession("1000", "codex", "default", root, root, root, modelLaunch{}, func(int) {})
	if err != nil {
		t.Fatal(err)
	}
	defer s.stop()
	a := &console{ctx: context.Background(), current: s}
	server := httptest.NewServer(a)
	defer server.Close()
	const site = "https://nas.test:5667"
	h := http.Header{}
	h.Set("Origin", site)
	h.Set("X-Trim-Userid", "1000")
	h.Set("X-Trim-Isadmin", "true")
	wsURL := "ws" + strings.TrimPrefix(server.URL, "http") + prefix + "/ws?id=" + s.info.ID + "&site=" + site
	ws, _, err := websocket.DefaultDialer.Dial(wsURL, h)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err = ws.WriteJSON(map[string]string{"type": "authorize", "csrf": a.guard.token("1000", site, pageSlot(time.Now()))}); err != nil {
		t.Fatal(err)
	}
	if kind, b, err := ws.ReadMessage(); err != nil || kind != websocket.TextMessage || string(b) != `{"type":"ready"}` {
		t.Fatal("PTY verification failed")
	}
	// An unverified connection must not replace this peer or see any history.
	other, _, err := websocket.DefaultDialer.Dial(wsURL, h)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	other.SetReadDeadline(time.Now().Add(3 * time.Second))
	if err = other.WriteJSON(map[string]string{"type": "authorize", "csrf": "invalid"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err = other.ReadMessage(); !websocket.IsCloseError(err, 1008) {
		t.Fatal("unverified terminal should close without output")
	}
	if err = ws.WriteJSON(map[string]any{"type": "resize", "cols": 90, "rows": 30}); err != nil {
		t.Fatal(err)
	}
	if err = ws.WriteJSON(map[string]string{"type": "input", "data": "demo\r"}); err != nil {
		t.Fatal(err)
	}
	var text string
	for !strings.Contains(text, "received:demo") {
		_, data, err := ws.ReadMessage()
		if err != nil {
			t.Fatalf("%v %q", err, text)
		}
		text += string(data)
	}
}
func TestOfficialArchive(t *testing.T) {
	path := os.Getenv("TEST_CODEX_ARCHIVE")
	if path == "" {
		t.Skip("pass pinned package path")
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h := sha512.New()
	n, err := io.Copy(h, f)
	if err != nil || n != archiveSize || hex.EncodeToString(h.Sum(nil)) != archiveSHA512 {
		t.Fatal("archive integrity")
	}
	f.Seek(0, 0)
	tmp := t.TempDir()
	if err = unpack(f, tmp); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(filepath.Join(tmp, "bin/codex"), "--version")
	cmd.Env = []string{"HOME=" + tmp, "CODEX_HOME=" + tmp, "PATH=/usr/bin:/bin"}
	output, err := cmd.Output()
	if err != nil || strings.TrimSpace(string(output)) != "codex-cli "+release {
		t.Fatalf("%s %v", output, err)
	}
}
