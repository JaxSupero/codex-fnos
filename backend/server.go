package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const prefix = "/app/codex-nas"
const version = "1.3.0"

var workspaceName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,47}$`)

type console struct {
	// Serialize the final workspace check and launch with delete, restore, and
	// provider changes. The mutex is never held while a model generates a reply.
	activityMu   sync.Mutex
	chats        chatStore
	bookmarkMu   sync.Mutex
	guard        pageGuard
	ctx          context.Context
	data, assets string
	mu           sync.Mutex
	installing   bool
	installErr   string
	current      *session
	logs         map[string][]string
}

func privateDir(p string) error {
	if err := os.Mkdir(p, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	st, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !st.IsDir() || st.Mode().Perm() != 0700 {
		return fmt.Errorf("私有目录权限无效: %s", filepath.Base(p))
	}
	return nil
}
func (a *console) userPaths(uid string) (string, string, error) {
	base := filepath.Join(a.data, "users", uid)
	home, work := filepath.Join(base, "home"), filepath.Join(base, "workspaces")
	for _, p := range []string{base, home, filepath.Join(home, ".codex"), work, filepath.Join(work, "default")} {
		if err := privateDir(p); err != nil {
			return "", "", err
		}
	}
	return home, work, nil
}
func (a *console) event(uid, text string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.logs == nil {
		a.logs = map[string][]string{}
	}
	l := a.logs[uid]
	if len(l) == 100 {
		l = l[1:]
	}
	a.logs[uid] = append(l, time.Now().Format("15:04:05")+"  "+text)
}
func runtimeInstalled(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, "bin", "codex"))
	return err == nil && st.Mode().IsRegular() && st.Mode().Perm()&0100 != 0
}
func adminUID(r *http.Request) string {
	if r.Header.Get("X-Trim-Isadmin") != "true" {
		return ""
	}
	uid, err := strconv.ParseUint(r.Header.Get("X-Trim-Userid"), 10, 32)
	if err != nil {
		return ""
	}
	return strconv.FormatUint(uid, 10)
}
func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func issue(w http.ResponseWriter, status int, text string) {
	reply(w, status, map[string]string{"error": text})
}
func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	limit := int64(4096)
	// Preserve the small limit for control operations. Chat bounds the decoded prompt too.
	route := strings.TrimPrefix(r.URL.Path, prefix)
	if route == "/api/chat" && r.Method == "POST" {
		limit = 128 << 10
	}
	if route == "/api/paths" || route == "/api/session" || route == "/api/models" {
		limit = 16 << 10
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	decoder.DisallowUnknownFields()
	if decoder.Decode(v) != nil || decoder.Decode(new(any)) != io.EOF {
		issue(w, 400, "请求格式无效")
		return false
	}
	return true
}
func (a *console) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self' 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; font-src 'self'; frame-ancestors 'self'; form-action 'none'; base-uri 'none'")
	uid := adminUID(r)
	if uid == "" {
		issue(w, 403, "请从飞牛桌面以管理员身份打开应用")
		return
	}
	p := r.URL.Path
	if p == prefix {
		p = "/"
	} else if strings.HasPrefix(p, prefix+"/") {
		p = strings.TrimPrefix(p, prefix)
	}
	if r.Method == http.MethodPost || r.Method == http.MethodDelete {
		if !a.guard.unwrap(w, r, uid) {
			return
		}
	}
	if a.ctx.Err() != nil {
		issue(w, 503, "控制台正在停止")
		return
	}
	runtimeDir := filepath.Join(a.data, "runtime", release)
	switch {
	case r.Method == "GET" && (p == "/" || strings.HasPrefix(p, "/static/")):
		name := "index.html"
		if p != "/" {
			name = strings.TrimPrefix(p, "/static/")
		}
		switch name {
		case "index.html", "console.css", "console.js", "icons.js", "models.js", "manage.css", "studio.js", "studio.css", "vendor/trim.js", "vendor/vue.runtime.global.prod.js", "vendor/xterm.js", "vendor/xterm.css", "vendor/addon-fit.js":
			http.ServeFile(w, r, filepath.Join(a.assets, name))
		default:
			issue(w, 404, "资源不存在")
		}
	case (p == "/api/models" && (r.Method == "POST" || r.Method == "DELETE")) || (p == "/api/models/select" && r.Method == "POST"):
		a.modelAPI(w, r, uid, p)
	case (p == "/api/workspaces" && r.Method == "DELETE") || (p == "/api/workspaces/restore" && r.Method == "POST"):
		a.activityMu.Lock()
		defer a.activityMu.Unlock()
		a.trashAPI(w, r, uid)
	case p == "/api/chat" || p == "/api/chats" || p == "/api/chat/stop":
		a.chatAPI(w, r, uid, p, runtimeDir)
	case (p == "/api/roots" && r.Method == "GET") || (p == "/api/paths" && (r.Method == "POST" || r.Method == "DELETE")):
		a.projectAPI(w, r, uid)
	case r.Method == "GET" && p == "/api/state":
		site := pageSite(r)
		if r.URL.Query().Has("site") && !pageMatches(r, site) {
			issue(w, 403, "[FN-SITE] 控制台页面来源不一致，请从飞牛桌面重新打开")
			return
		}
		home, work, err := a.userPaths(uid)
		if err != nil {
			issue(w, 500, "无法准备应用私有目录")
			return
		}
		d, err := os.ReadDir(work)
		if err != nil {
			issue(w, 500, "无法读取工作区")
			return
		}
		names := []string{}
		for _, e := range d {
			if e.IsDir() && workspaceName.MatchString(e.Name()) {
				names = append(names, e.Name())
			}
		}
		paths, err := readBookmarks(home)
		if err != nil {
			issue(w, 500, err.Error())
			return
		}
		names = append(names, paths...)
		trash, err := trashedNames(work)
		if err != nil {
			issue(w, 500, err.Error())
			return
		}
		db, err := readModels(home)
		if err != nil {
			issue(w, 500, err.Error())
			return
		}
		a.chats.mu.Lock()
		runningChat, runningSpace := "", ""
		if j := a.chats.jobs[uid]; j != nil {
			runningChat, runningSpace = j.rec.ID, j.rec.Workspace
		}
		a.chats.mu.Unlock()
		st, statErr := os.Lstat(filepath.Join(home, ".codex", "auth.json"))
		hasAuthFile := statErr == nil && st.Mode().IsRegular()
		a.mu.Lock()
		s := a.current
		v := map[string]any{
			"activeChat": runningChat, "activeWorkspace": runningSpace, "workspaceRoot": work,
			"models": db.public(), "trash": trash,
			"version": version, "release": release, "installed": runtimeInstalled(runtimeDir),
			"installing": a.installing, "installError": a.installErr, "workspaces": names,
			"uid": uid, "username": r.Header.Get("X-Trim-Username"), "hasAuthFile": hasAuthFile,
		}
		a.mu.Unlock()
		if site != "" {
			v["csrf"] = a.guard.token(uid, site, pageSlot(time.Now()))
		}
		if s != nil && s.uid == uid {
			v["session"] = s.state()
		}
		reply(w, 200, v)
	case r.Method == "GET" && p == "/api/plugins":
		a.listPlugins(w, r, uid, runtimeDir)
	case r.Method == "POST" && p == "/api/install":
		if !decode(w, r, &struct{}{}) {
			return
		}
		a.mu.Lock()
		if a.installing || runtimeInstalled(runtimeDir) {
			a.mu.Unlock()
			issue(w, 409, "运行时已安装或正在下载")
			return
		}
		a.installing = true
		a.installErr = ""
		a.mu.Unlock()
		a.event(uid, "开始下载官方 Codex "+release)
		go func() {
			err := installRuntime(a.ctx, filepath.Dir(runtimeDir))
			a.mu.Lock()
			a.installing = false
			if err != nil {
				a.installErr = "安装失败：请检查 NAS 的网络、磁盘空间和平台兼容性"
			}
			a.mu.Unlock()
			if err != nil {
				a.event(uid, "运行时安装失败："+err.Error())
			} else {
				a.event(uid, "运行时安装完成，已验证版本")
			}
		}()
		reply(w, 202, map[string]bool{"ok": true})
	case r.Method == "POST" && p == "/api/workspaces":
		var in struct{ Name string }
		if !decode(w, r, &in) {
			return
		}
		if !workspaceName.MatchString(in.Name) {
			issue(w, 400, "工作区名须为 1–48 个英文字母、数字、连字符或下划线，且以字母或数字开头")
			return
		}
		_, root, err := a.userPaths(uid)
		if err != nil {
			issue(w, 500, "无法准备应用私有目录")
			return
		}
		a.activityMu.Lock()
		defer a.activityMu.Unlock()
		if nameInTrash(root, in.Name) {
			issue(w, 409, "回收站已有同名工作区，请先恢复，或使用其他名称")
			return
		}
		if err = os.Mkdir(filepath.Join(root, in.Name), 0700); err != nil {
			if errors.Is(err, os.ErrExist) {
				issue(w, 409, "工作区已存在")
			} else {
				issue(w, 500, "工作区创建失败")
			}
			return
		}
		a.event(uid, "已创建工作区 "+in.Name)
		reply(w, 201, map[string]string{"name": in.Name})
	case r.Method == "POST" && p == "/api/session":
		a.startSession(w, r, uid, runtimeDir)
	case r.Method == "DELETE" && p == "/api/session":
		var in struct {
			ID string `json:"id"`
		}
		if !decode(w, r, &in) {
			return
		}
		a.mu.Lock()
		s := a.current
		a.mu.Unlock()
		if s == nil || s.uid != uid {
			issue(w, 404, "当前没有你的会话")
			return
		}
		if in.ID != "" && in.ID != s.info.ID {
			issue(w, 409, "会话已变更，请刷新后重试")
			return
		}
		s.stop()
		reply(w, 200, s.snapshot())
	case r.Method == "GET" && p == "/api/logs":
		a.mu.Lock()
		lines := append([]string{}, a.logs[uid]...)
		a.mu.Unlock()
		reply(w, 200, map[string][]string{"lines": lines})
	case r.Method == "GET" && p == "/ws":
		if !pageMatches(r, pageSite(r)) {
			issue(w, 403, "[FN-SITE] 拒绝跨站终端连接")
			return
		}
		a.mu.Lock()
		s := a.current
		a.mu.Unlock()
		if s == nil || s.uid != uid || s.info.ID != r.URL.Query().Get("id") {
			issue(w, 404, "会话不存在")
			return
		}
		s.connect(w, r, &a.guard)
	default:
		issue(w, 404, "接口不存在")
	}
}

func (a *console) startSession(w http.ResponseWriter, r *http.Request, uid, runtimeDir string) {
	var in struct{ Mode, Workspace, ProfileID string }
	if !decode(w, r, &in) {
		return
	}
	if in.Mode != "codex" && in.Mode != "login" && in.Mode != "logout" {
		issue(w, 400, "未知会话类型")
		return
	}
	if in.Mode != "codex" {
		in.Workspace = "default"
	}
	if !filepath.IsAbs(in.Workspace) && !workspaceName.MatchString(in.Workspace) {
		issue(w, 400, "无效工作区")
		return
	}
	if !runtimeInstalled(runtimeDir) {
		issue(w, 409, "请先安装 Codex 运行时")
		return
	}
	home, root, err := a.userPaths(uid)
	if err != nil {
		issue(w, 500, "无法准备应用私有目录")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	a.activityMu.Lock()
	defer a.activityMu.Unlock()
	work, err := workspaceDir(ctx, uid, home, root, in.Workspace, true)
	if err != nil {
		issue(w, 403, err.Error())
		return
	}
	var model modelLaunch
	if in.Mode == "codex" {
		model, home, err = prepareModel(home, uid, in.ProfileID)
		if err != nil {
			issue(w, 409, err.Error())
			return
		}
	}
	a.mu.Lock()
	if a.ctx.Err() != nil {
		a.mu.Unlock()
		issue(w, 503, "控制台正在停止")
		return
	}
	if a.current != nil && a.current.snapshot().Active {
		a.mu.Unlock()
		issue(w, 409, "已有运行中的会话，请先结束再切换")
		return
	}
	s, err := newSession(uid, in.Mode, in.Workspace, work, home, runtimeDir, model, func(code int) { a.event(uid, fmt.Sprintf("%s 会话退出（%d）", in.Mode, code)) })
	if err == nil {
		a.current = s
	}
	a.mu.Unlock()
	if err != nil {
		issue(w, 500, "无法启动 Codex 终端")
		a.event(uid, "无法启动 Codex 终端")
		return
	}
	a.event(uid, "已开启 "+in.Mode+" 会话")
	reply(w, 201, s.snapshot())
}

// Empty name tests all workspaces of this administrator (provider changes).
func (a *console) workspaceBusy(uid, name string) bool {
	a.mu.Lock()
	s := a.current
	a.mu.Unlock()
	if s != nil && s.uid == uid {
		x := s.snapshot()
		if x.Active && (name == "" || x.Workspace == name) {
			return true
		}
	}
	a.chats.mu.Lock()
	defer a.chats.mu.Unlock()
	j := a.chats.jobs[uid]
	return j != nil && (name == "" || j.rec.Workspace == name)
}
