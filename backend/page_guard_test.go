package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const publicPage = "https://nas.example.test:5667"

func actionBody(t *testing.T, site, csrf, payload string) string {
	t.Helper()
	b, err := json.Marshal(actionEnvelope{Site: site, CSRF: csrf, Data: json.RawMessage(payload)})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func fixtureConsole(t *testing.T) *console {
	t.Helper()
	root := t.TempDir()
	for _, sub := range []string{"users", "runtime"} {
		if err := privateDir(filepath.Join(root, sub)); err != nil {
			t.Fatal(err)
		}
	}
	return &console{ctx: context.Background(), data: root, assets: "../app/ui/console"}
}

// Reproduce a Unix gateway that forwards an internal Host and no custom
// request header. State and mutation are independent HTTP requests.
func forwarded(method, path, body string) *http.Request {
	r := httptest.NewRequest(method, "http://localhost"+prefix+"/api/"+path, strings.NewReader(body))
	r.Header.Set("X-Trim-Isadmin", "true")
	r.Header.Set("X-Trim-Userid", "1000")
	r.Header.Set("X-Forwarded-Proto", "http")
	if method != "GET" {
		r.Header.Set("Content-Type", "application/json; charset=utf-8")
		r.Header.Set("Origin", publicPage)
	}
	return r
}
func proofFromState(t *testing.T, a *console, site string) string {
	t.Helper()
	w := httptest.NewRecorder()
	r := forwarded("GET", "state?site="+url.QueryEscape(site), "")
	a.ServeHTTP(w, r)
	var state struct {
		CSRF string `json:"csrf"`
	}
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &state) != nil || len(state.CSRF) != 64 {
		t.Fatalf("state %d: no usable proof", w.Code)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("state must not be cached or exposed cross-origin")
	}
	return state.CSRF
}

func TestForwardedActions(t *testing.T) {
	a := fixtureConsole(t)
	token := proofFromState(t, a, publicPage)
	for _, tc := range []struct{ name, origin, meta, host, proto string }{
		{"internal-host", publicPage, "same-origin", "", "http"},
		{"proxy-chain", publicPage, "", "nas.example.test:5667, internal", "https, http"},
		{"missing-origin", "", "", "localhost", "http"},
		{"opaque-origin", "null", "same-origin", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := actionBody(t, publicPage, token, `{"name":"`+tc.name+`"}`)
			r := forwarded("POST", "workspaces", body)
			r.Header.Del("Origin")
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.meta != "" {
				r.Header.Set("Sec-Fetch-Site", tc.meta)
			}
			r.Header.Set("X-Forwarded-Host", tc.host)
			r.Header.Set("X-Forwarded-Proto", tc.proto)
			w := httptest.NewRecorder()
			a.ServeHTTP(w, r)
			if w.Code != 201 {
				t.Fatalf("got %d: %s", w.Code, w.Body.String())
			}
		})
	}
	for _, tc := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "session", `{"mode":"login","workspace":"default"}`, 409},
		{"DELETE", "session", `{"id":"no-session"}`, 404},
		{"POST", "workspaces", `{"name":"one","unexpected":1}`, 400},
		{"POST", "install", `{"unexpected":true}`, 400},
		{"POST", "install", `null`, 400},
	} {
		r := forwarded(tc.method, tc.path, actionBody(t, publicPage, token, tc.body))
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("%s %s: HTTP %d", tc.method, tc.path, w.Code)
		}
	}
	// Every test uses an isolated app directory and never contacts npm.
	if err := os.Remove(filepath.Join(a.data, "runtime")); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	a.ServeHTTP(w, forwarded("POST", "install", actionBody(t, publicPage, token, `{}`)))
	if w.Code != 202 {
		t.Fatalf("install rejected: %d", w.Code)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.mu.Lock()
		running, n := a.installing, len(a.logs["1000"])
		a.mu.Unlock()
		if !running && n >= 6 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("installer not dispatched")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestGatewayRejectsUnverifiedActions(t *testing.T) {
	a := fixtureConsole(t)
	token := proofFromState(t, a, publicPage)
	for _, tc := range []struct {
		name        string
		status      int
		alter       func(*http.Request)
		site, proof string
	}{
		{"wrong-uid", 403, func(r *http.Request) { r.Header.Set("X-Trim-Userid", "1001") }, publicPage, token},
		{"not-admin", 403, func(r *http.Request) { r.Header.Set("X-Trim-Isadmin", "false") }, publicPage, token},
		{"no-token", 403, nil, publicPage, ""},
		{"different-site", 403, nil, "https://elsewhere.test", token},
		{"expired", 403, nil, publicPage, a.guard.token("1000", publicPage, pageSlot(time.Now())-2)},
		{"invalid-origin", 403, func(r *http.Request) { r.Header.Set("Origin", "https://other.example.test") }, publicPage, token},
		{"port-changed", 403, func(r *http.Request) { r.Header.Set("Origin", "https://nas.example.test:5666") }, publicPage, token},
		{"scheme-changed", 403, func(r *http.Request) { r.Header.Set("Origin", "http://nas.example.test:5667") }, publicPage, token},
		{"duplicate-origin", 403, func(r *http.Request) { r.Header.Add("Origin", publicPage) }, publicPage, token},
		{"cross-site", 403, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") }, publicPage, token},
		{"same-site-not-origin", 403, func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "same-site") }, publicPage, token},
		{"not-json", 415, func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }, publicPage, token},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := forwarded("POST", "workspaces", actionBody(t, tc.site, tc.proof, `{"name":"blocked"}`))
			if tc.alter != nil {
				tc.alter(r)
			}
			a.ServeHTTP(w, r)
			if w.Code != tc.status || strings.Contains(w.Body.String(), token) {
				t.Fatalf("unexpected result: %d", w.Code)
			}
		})
	}
	w := httptest.NewRecorder()
	r := forwarded("POST", "install", `{}`)
	r.Header.Set("X-Codex-Request", "1")
	a.ServeHTTP(w, r)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "FN-PAGE") {
		t.Fatal("stale UI must not trigger installation")
	}
}

func TestPageBinding(t *testing.T) {
	a := fixtureConsole(t)
	for _, site := range []string{"https://nas.example:443", "http://192.168.1.10:5666", "https://[fd00::1]:5667"} {
		tk := proofFromState(t, a, site)
		if !a.guard.valid("1000", site, tk, time.Now()) {
			t.Fatal("missing valid proof")
		}
		if new(pageGuard).valid("1000", site, tk, time.Now()) {
			t.Fatal("restart must invalidate stale tokens")
		}
	}
	req := forwarded("GET", "state", "")
	req.Header.Set("Origin", "https://Nas.Example:443")
	if !pageMatches(req, "https://nas.example") {
		t.Fatal("default HTTPS port normalization")
	}
	for _, site := range []string{"null", "data:,test", "file:///x", "https://user@nas.example", "https://nas.example?x", "https://nas.example/foo", "https://nas.example:90000"} {
		r := forwarded("GET", "state?site="+url.QueryEscape(site), "")
		w := httptest.NewRecorder()
		a.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatal("invalid page accepted")
		}
	}
}
