package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDshMetrics(t *testing.T) {
	now := time.Now()
	s := parseStat("42 (example ) test) R 1 2 3 4 5 6 7 8 9 10 120 30 0 0 0 0 1 0 1234 0 512", now)
	if s.start != 1234 || s.ticks != 150 || s.pages != 512 {
		t.Fatalf("unexpected stat %+v", s)
	}
	m := processStats{last: s}
	n := s
	n.ticks += 100
	n.at = now.Add(2 * time.Second)
	var v processInfo
	m.measure(n, &v)
	if v.MemoryMB == nil || *v.MemoryMB != float64(os.Getpagesize()*512)/(1<<20) || v.CPUPercent == nil || *v.CPUPercent != 50 {
		t.Fatal("metrics mismatch")
	}
	n.start++
	var v2 processInfo
	m.measure(n, &v2)
	if v2.MemoryMB != nil || v2.CPUPercent != nil {
		t.Fatal("reused pid")
	}
}
func TestConsoleViews(t *testing.T) {
	root := t.TempDir()
	if err := privateDir(filepath.Join(root, "users")); err != nil {
		t.Fatal(err)
	}
	a := &console{ctx: context.Background(), data: root, assets: "../app/ui/console"}
	home, _, err := a.userPaths("1000")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(home, ".codex", "auth.json"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	a.current = &session{uid: "1000", peer: &terminalPeer{}, info: sessionInfo{ID: "one", Active: true}, stats: monitorProcess(os.Getpid())}
	get := func(path, uid string, code int) string {
		r := httptest.NewRequest("GET", "https://nas.test"+prefix+path, nil)
		if uid != "" {
			r.Header.Set("X-Trim-Userid", uid)
			r.Header.Set("X-Trim-Isadmin", "true")
			r.Header.Set("X-Trim-Username", "test")
		}
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: %d", path, w.Code)
		}
		return w.Body.String()
	}
	js := get("/static/icons.js", "1000", 200)
	if !strings.Contains(js, "consoleArt") {
		t.Fatal("icons missing")
	}
	for _, f := range []string{"console.css", "console.js", "vendor/vue.runtime.global.prod.js", "vendor/xterm.js", "vendor/xterm.css", "vendor/addon-fit.js"} {
		get("/static/"+f, "1000", 200)
	}
	get("/api/state", "", 403)
	get("/api/plugins", "", 403)
	get("/api/plugins", "1000", 409)
	owner := get("/api/state", "1000", 200)
	other := get("/api/state", "1001", 200)
	for _, field := range []string{`"connected":true`, `"hasAuthFile":true`, `"pid":`, `"memoryMB":`, `"uptimeSeconds":`} {
		if !strings.Contains(owner, field) || strings.Contains(other, field) {
			t.Fatalf("invalid scope for %s", field)
		}
	}
	bin := filepath.Join(root, "runtime", release, "bin")
	if err = os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TEST_CLI_PARENT_MARKER", "fixture")
	fixture := `#!/bin/sh
set -eu
test "$*" = 'plugin list --json'
test "$PWD" = "$HOME"
test -z "${TEST_CLI_PARENT_MARKER+x}"
test "$CODEX_HOME" = "$HOME/.codex"
printf '%s\n' '{"installed":[{"name":"demo","enabled":false,"version":"1.2.0","path":"private-fixture"}],"available":[{"name":"other-plugin"}]}'
`
	if err = os.WriteFile(filepath.Join(bin, "codex"), []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	output := get("/api/plugins", "1000", 200)
	var j struct{ Plugins []plugin }
	if json.Unmarshal([]byte(output), &j) != nil || len(j.Plugins) != 1 || j.Plugins[0].Name != "demo" || strings.Contains(output, "private-fixture") {
		t.Fatalf("plugin projection failed: %s", output)
	}
}
