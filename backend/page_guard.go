package main

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The fnOS gateway authenticates the administrator on every request. It can
// rewrite Host, terminate TLS and filter nonstandard headers. Never derive the
// external origin from an arbitrary hop in the chain of proxy headers.
//
// On the same-origin state fetch the page supplies its serialized public web
// origin. This value is context for a CSRF token, NOT proof of authority. Only
// a document able to read the authenticated JSON response can return the MAC.
// Do not enable CORS or cache these responses at a reverse proxy.
type pageGuard struct {
	once sync.Once
	key  [32]byte
}

func webOrigin(raw string) (string, bool) {
	if len(raw) > 512 || strings.ContainsAny(raw, "?#,\\ \t\r\n%") {
		return "", false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Path != "" || u.Opaque != "" || strings.HasSuffix(u.Host, ":") {
		return "", false
	}
	port := u.Port()
	if port != "" {
		if _, err := strconv.ParseUint(port, 10, 16); err != nil {
			return "", false
		}
	}
	host := strings.ToLower(u.Host)
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		host = strings.TrimSuffix(host, ":"+port)
	}
	return u.Scheme + "://" + host, true
}

// Reject positive evidence of cross-origin requests. Browsers on plain LAN
// HTTP may omit Fetch Metadata; Origin can be absent or opaque in WebViews.
// These cases STILL require a valid token before any action / PTY attachment.
func pageMatches(r *http.Request, site string) bool {
	page, ok := webOrigin(site)
	if !ok {
		return false
	}
	meta := r.Header.Values("Sec-Fetch-Site")
	if len(meta) > 0 && (len(meta) != 1 || meta[0] != "same-origin") {
		return false
	}
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	if origins[0] == "null" {
		return true
	}
	origin, ok := webOrigin(origins[0])
	return ok && page == origin
}

func pageSite(r *http.Request) string {
	sites := r.URL.Query()["site"]
	if len(sites) != 1 {
		return ""
	}
	return sites[0]
}

// Window overlap prevents an expiry race between a state refresh and a click.
func pageSlot(now time.Time) int64 { return now.Unix() / 1800 }
func (g *pageGuard) token(uid, site string, slot int64) string {
	g.once.Do(func() {
		if _, err := rand.Read(g.key[:]); err != nil {
			panic("CSRF key generation failed")
		}
	})
	mac := hmac.New(sha256.New, g.key[:])
	fmt.Fprintf(mac, "codex-nas/page/v1\x00%s\x00%s\x00%d", uid, site, slot)
	return hex.EncodeToString(mac.Sum(nil))
}
func (g *pageGuard) valid(uid, site, proof string, now time.Time) bool {
	if uid == "" || site == "" || len(proof) != 64 {
		return false
	}
	slot := pageSlot(now)
	return hmac.Equal([]byte(proof), []byte(g.token(uid, site, slot))) || hmac.Equal([]byte(proof), []byte(g.token(uid, site, slot-1)))
}

type actionEnvelope struct {
	Site string          `json:"site"`
	CSRF string          `json:"csrf"`
	Data json.RawMessage `json:"data"`
}

// Verify the envelope centrally, before dispatch to any mutation handler.
// Keep the original size limit and strict per-operation JSON schema.
func (g *pageGuard) unwrap(w http.ResponseWriter, r *http.Request, uid string) bool {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" || len(r.Header.Values("Content-Type")) != 1 {
		issue(w, 415, "[FN-JSON] 请求格式不正确，请检查网关是否保留 application/json")
		return false
	}
	var req actionEnvelope
	if !decode(w, r, &req) {
		return false
	}
	if !g.valid(uid, req.Site, req.CSRF, time.Now()) {
		issue(w, 403, "[FN-PAGE] 页面校验已失效，请关闭旧窗口后从飞牛桌面重新打开")
		return false
	}
	if !pageMatches(r, req.Site) {
		issue(w, 403, "[FN-SITE] 请求来源与控制台不一致，请从飞牛桌面打开并检查反代设置")
		return false
	}
	if len(req.Data) == 0 || req.Data[0] != '{' {
		issue(w, 400, "[FN-DATA] 缺少操作参数")
		return false
	}
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(req.Data))
	r.ContentLength = int64(len(req.Data))
	return true
}
