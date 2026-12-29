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

type modelView struct {
	Active   string `json:"active"`
	Rev      uint64 `json:"rev"`
	Profiles []struct {
		modelProfile
		HasKey bool `json:"hasKey"`
	} `json:"profiles"`
}

// All contexts, endpoints and keys in these tests are disposable fixtures.
func TestModelProfiles(t *testing.T) {
	a := newChatConsole(t)
	const uid = "1000"
	const key = "synthetic-fixture-only"
	req := modelInput{Name: "测试", BaseURL: "https://EXAMPLE.test/v1/", Model: "sample/thing:1.2", APIKey: key, Effort: "high"}
	submit := func(route, verb string, data modelInput, want int) modelView {
		t.Helper()
		res := chatRequest(t, a, uid, verb, route, data, want)
		if strings.Contains(string(res), key) || strings.Contains(string(res), "sealed") || strings.Contains(string(res), "apiKey") {
			t.Fatal("private settings returned")
		}
		var x modelView
		if want == 200 && json.Unmarshal(res, &x) != nil {
			t.Fatal("unexpected settings response")
		}
		return x
	}
	res := submit("models", "POST", req, 200)
	if res.Rev != 1 || len(res.Profiles) != 1 || !res.Profiles[0].HasKey || res.Profiles[0].BaseURL != "https://example.test/v1" || res.Profiles[0].ID != res.Active || res.Active == "" {
		t.Fatal("bad profile metadata")
	}
	home, _, err := a.userPaths(uid)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{modelFile(home), filepath.Join(filepath.Dir(home), "models.key")} {
		st, err := os.Lstat(p)
		if err != nil || st.Mode().Perm() != 0600 {
			t.Fatal("settings permission")
		}
		b, err := os.ReadFile(p)
		if err != nil || strings.Contains(string(b), key) {
			t.Fatal("private settings storage")
		}
	}
	for _, route := range []string{"state", "logs"} {
		raw := chatRequest(t, a, uid, "GET", route, nil, 200)
		if strings.Contains(string(raw), key) || strings.Contains(string(raw), "sealed") {
			t.Fatal("private field in public data")
		}
	}
	raw := chatRequest(t, a, "1001", "GET", "state", nil, 200)
	if strings.Contains(string(raw), res.Active) || strings.Contains(string(raw), "example.test") {
		t.Fatal("cross-user metadata")
	}
	launch, dir, err := prepareModel(home, uid, res.Active)
	if err != nil || launch.key != key || dir == home {
		t.Fatal("prepare active profile")
	}
	if strings.Contains(strings.Join(launch.flags(), " "), key) {
		t.Fatal("key in argument list")
	}
	if _, _, err = prepareModel(home, uid, ""); err == nil {
		t.Fatal("stale default accepted")
	}
	submit("models", "POST", req, 409)
	req.ID = res.Active
	req.Rev = res.Rev
	req.APIKey = ""
	req.Name = "重命名"
	req.BaseURL = "https://example.test/different"
	submit("models", "POST", req, 400)
	req.BaseURL = "https://example.test/v1"
	renamed := submit("models", "POST", req, 200)
	if renamed.Active != res.Active || !renamed.Profiles[0].HasKey {
		t.Fatal("same route lost key or history")
	}
	req.Model = "new-model"
	req.Rev = renamed.Rev
	changed := submit("models", "POST", req, 200)
	if changed.Active == res.Active {
		t.Fatal("changed model reused thread namespace")
	}
	same, _, err := prepareModel(home, uid, changed.Active)
	if err != nil || same.key != key {
		t.Fatal("model update lost key")
	}
	req.ID = changed.Active
	req.Rev = changed.Rev
	req.NoKey = true
	cleared := submit("models", "POST", req, 200)
	if cleared.Profiles[0].HasKey {
		t.Fatal("clear key failed")
	}
	def := submit("models/select", "POST", modelInput{Rev: cleared.Rev}, 200)
	l, h, err := prepareModel(home, uid, "")
	if err != nil || h != home || l.key != "" || len(l.flags()) != 0 || def.Active != "" {
		t.Fatal("default settings not restored")
	}
	selected := submit("models/select", "POST", modelInput{Rev: def.Rev, ID: cleared.Active}, 200)
	if selected.Active != cleared.Active {
		t.Fatal("select failed")
	}
	deleted := submit("models", "DELETE", modelInput{Rev: selected.Rev, ID: selected.Active}, 200)
	if deleted.Active != "" || len(deleted.Profiles) != 0 {
		t.Fatal("delete failed")
	}
}

func TestModelValidation(t *testing.T) {
	for _, base := range []string{"", "https://example.test/v1/responses", "https://example.test/v1/chat/completions", "https://example.test/v1?token=fixture", "https://demo:placeholder@example.test/", "file:///fake", "http://example.test/v1", "http://192.168.2.40/v1", "https://example.test:0/v1", "https://example.test:70000/v1", "https://example.test/../v1"} {
		if _, err := canonicalBase(base, true); err == nil {
			t.Errorf("invalid service URL accepted: %q", base)
		}
	}
	for _, base := range []string{"http://127.0.0.1:11434/v1", "http://[::1]:8000/v1", "http://192.168.1.2:1234/v1", "https://api.example.test/compat/v1"} {
		if _, err := canonicalBase(base, false); err != nil {
			t.Errorf("valid service URL rejected: %q", base)
		}
	}
	a := fixtureConsole(t)
	for _, route := range []string{"models", "models/select", "workspaces/restore"} {
		r := forwarded("POST", route, `{}`)
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("missing action guard on %s", route)
		}
	}
}

func TestProfileBoundChatAndWorkspace(t *testing.T) {
	a := newChatConsole(t)
	const uid = "1000"
	profile := modelInput{Name: "Loopback", BaseURL: "http://127.0.0.1:12345/v1", Model: "vendor/demo", NoKey: true}
	var db modelView
	if err := json.Unmarshal(chatRequest(t, a, uid, "POST", "models", profile, 200), &db); err != nil {
		t.Fatal(err)
	}
	a.chats.run = func(ctx context.Context, home, rt, cwd, thread, prompt string, write bool, emit func(string, string)) error {
		if filepath.Base(home) != db.Active || filepath.Base(cwd) != "demo" {
			return errors.New("wrong home or workspace")
		}
		emit("thread", "test-hidden-thread")
		emit("delta", "ok")
		return nil
	}
	chatRequest(t, a, uid, "POST", "workspaces", map[string]string{"name": "demo"}, 201)
	msg := map[string]any{"workspace": "demo", "prompt": "example"}
	chatRequest(t, a, uid, "POST", "chat", msg, 409)
	msg["profileId"] = db.Active
	x := decodeView(t, chatRequest(t, a, uid, "POST", "chat", msg, 202))
	waitDone(t, a, uid)
	x = decodeView(t, chatRequest(t, a, uid, "GET", "chat?id="+x.ID, nil, 200))
	if x.Error != "" || x.ProfileID != db.Active || x.ModelLabel != profile.Model {
		t.Fatal("wrong profile on chat")
	}
	msg["id"] = x.ID
	msg["rev"] = x.Rev
	trashAction(t, a, uid, "DELETE", "demo", 200)
	chatRequest(t, a, uid, "POST", "chat", msg, 403)
	trashAction(t, a, uid, "POST", "demo", 200)
	chatRequest(t, a, uid, "POST", "models/select", modelInput{Rev: db.Rev}, 200)
	chatRequest(t, a, uid, "POST", "chat", msg, 409)
	msg["profileId"] = ""
	chatRequest(t, a, uid, "POST", "chat", msg, 409)
	chatRequest(t, a, uid, "POST", "models/select", modelInput{Rev: db.Rev + 1, ID: db.Active}, 200)
	msg["profileId"] = db.Active
	chatRequest(t, a, uid, "POST", "chat", msg, 202)
	waitDone(t, a, uid)
	a.current = &session{uid: uid, info: sessionInfo{Active: true, Workspace: "default"}}
	chatRequest(t, a, uid, "POST", "models/select", modelInput{Rev: db.Rev + 2}, 409)
}

// Run the actual terminal launch path against a fixture CLI. The marker is not
// sent to stdout; only Codex chat, never login/logout, should get the profile.
func TestModelTerminalAndDeviceLogin(t *testing.T) {
	a := newChatConsole(t)
	const uid = "1000"
	const marker = "demo-marker-not-a-credential"
	req := modelInput{Name: "测试配置", BaseURL: "https://example.test/v1", Model: "vendor/thing:1.0", Effort: "medium", APIKey: marker}
	var cfg modelView
	if err := json.Unmarshal(chatRequest(t, a, uid, "POST", "models", req, 200), &cfg); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(a.data, "runtime", release, "bin", "codex")
	fixture := `#!/bin/sh
set -eu
test "$CODEX_HOME" = "$HOME/.codex"
case "$*" in
 *'login --device-auth'*) test -z "${CODEX_NAS_PROVIDER_TOKEN+x}"; echo login > "$HOME/seen" ;;
 *'logout'*) test -z "${CODEX_NAS_PROVIDER_TOKEN+x}"; echo logout > "$HOME/seen" ;;
 *)
  test "$CODEX_NAS_PROVIDER_TOKEN" = 'demo-marker-not-a-credential'
  for value in 'model_provider="nas_custom"' 'model="vendor/thing:1.0"' 'model_reasoning_effort="medium"' 'base_url="https://example.test/v1"' 'wire_api="responses"' 'env_key="CODEX_NAS_PROVIDER_TOKEN"' 'shell_environment_policy.exclude=["CODEX_NAS_PROVIDER_TOKEN"]' '--sandbox workspace-write' '--ask-for-approval on-request'; do
   case "$*" in *"$value"*) ;; *) exit 21;; esac
  done
  echo codex > "$HOME/seen" ;;
esac
`
	if err := os.WriteFile(bin, []byte(fixture), 0700); err != nil {
		t.Fatal(err)
	}
	home, _, err := a.userPaths(uid)
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"codex", "login", "logout"} {
		launch := map[string]string{"mode": mode, "workspace": "default", "profileId": cfg.Active}
		chatRequest(t, a, uid, "POST", "session", launch, 201)
		a.mu.Lock()
		s := a.current
		a.mu.Unlock()
		if s == nil {
			t.Fatal("missing terminal")
		}
		select {
		case <-s.done:
		case <-time.After(4 * time.Second):
			s.stop()
			t.Fatal("fixture failed to exit")
		}
		d := home
		if mode == "codex" {
			d = filepath.Join(filepath.Dir(home), "model-homes", cfg.Active)
		}
		data, err := os.ReadFile(filepath.Join(d, "seen"))
		if err != nil || strings.TrimSpace(string(data)) != mode || len(s.cmd.Env) != 0 || strings.Contains(strings.Join(s.cmd.Args, " "), marker) {
			t.Fatalf("unexpected %s launch", mode)
		}
	}
}
