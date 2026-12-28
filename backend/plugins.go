package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func codexEnv(home, runtimeDir string) []string {
	return []string{"HOME=" + home, "CODEX_HOME=" + filepath.Join(home, ".codex"), "PATH=" + filepath.Join(runtimeDir, "codex-path") + ":/usr/local/bin:/usr/bin:/bin", "LANG=C.UTF-8", "TERM=xterm-256color", "COLORTERM=truecolor"}
}

type plugin struct {
	Name        string `json:"name"`
	Marketplace string `json:"marketplace"`
	Enabled     *bool  `json:"enabled"`
	Version     string `json:"version"`
}
type limitedOutput []byte

func (out *limitedOutput) Write(p []byte) (int, error) {
	if len(p) > (1<<20)-len(*out) {
		return 0, io.ErrShortWrite
	}
	*out = append(*out, p...)
	return len(p), nil
}
func installedPlugins(data []byte) ([]plugin, bool) {
	var payload struct {
		Installed []map[string]any `json:"installed"`
	}
	if json.Unmarshal(data, &payload) != nil || payload.Installed == nil {
		return nil, false
	}
	list := []plugin{}
	for _, item := range payload.Installed {
		name, _ := item["name"].(string)
		market, _ := item["marketplace"].(string)
		version, _ := item["version"].(string)
		if market == "" {
			market, _ = item["marketplaceName"].(string)
		}
		if market == "" {
			market, _ = item["marketplace_name"].(string)
		}
		if v, ok := item["id"].(string); ok {
			n, m, _ := strings.Cut(v, "@")
			if name == "" {
				name = n
			}
			if market == "" {
				market = m
			}
		}
		var on *bool
		if b, ok := item["enabled"].(bool); ok {
			on = &b
		}
		list = append(list, plugin{Name: name, Marketplace: market, Enabled: on, Version: version})
	}
	return list, true
}
func (a *console) listPlugins(w http.ResponseWriter, r *http.Request, uid, runtimeDir string) {
	if !runtimeInstalled(runtimeDir) {
		issue(w, 409, "请先安装 Codex 运行时")
		return
	}
	home, _, err := a.userPaths(uid)
	if err != nil {
		issue(w, 500, "无法准备应用私有目录")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	stop := context.AfterFunc(a.ctx, cancel)
	defer stop()
	cmd := exec.CommandContext(ctx, filepath.Join(runtimeDir, "bin", "codex"), "plugin", "list", "--json")
	cmd.Dir = home
	cmd.Env = codexEnv(home, runtimeDir)
	cmd.WaitDelay = 500 * time.Millisecond
	var data limitedOutput
	cmd.Stdout = &data
	// Project only the installed-plugin fields; never forward stdout or stderr.
	err = cmd.Run()
	list, ok := installedPlugins(data)
	if err != nil || !ok {
		issue(w, 502, "无法读取已安装插件列表")
		return
	}
	reply(w, 200, map[string][]plugin{"plugins": list})
}
