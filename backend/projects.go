package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Only files under the authenticated administrator's private directory are
// written by the console. A saved path is a bookmark, never an access grant.
func writePrivateJSON(name string, v any) error {
	f, err := os.CreateTemp(filepath.Dir(name), ".saving-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(v)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), name)
}
func readPrivateJSON(path string, limit int64, out any) error {
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > limit {
		return errors.New("存储文件不可用")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return errors.New("无法读取记录")
	}
	return json.Unmarshal(data, out)
}
func bookmarkFile(home string) string { return filepath.Join(filepath.Dir(home), "projects.json") }
func readBookmarks(home string) ([]string, error) {
	names := []string{}
	if err := readPrivateJSON(bookmarkFile(home), 2<<20, &names); err != nil && !os.IsNotExist(err) {
		return nil, errors.New("无法读取已保存路径，请检查应用存储")
	}
	return names, nil
}

func workspaceDir(ctx context.Context, uid, home, root, name string, writable bool) (string, error) {
	if filepath.IsAbs(name) {
		names, err := readBookmarks(home)
		if err != nil {
			return "", err
		}
		if !slices.Contains(names, name) {
			return "", errors.New("请先在「目录」添加这个 NAS 路径")
		}
		// Refresh both the fnOS grant and the current user's ACL before every launch.
		p, err := checkExternal(ctx, uid, name, writable)
		if err != nil {
			return "", err
		}
		if p != name {
			return "", errors.New("授权路径已变化，请重新添加")
		}
		return p, nil
	}
	if !workspaceName.MatchString(name) {
		return "", errors.New("无效的工作区名称")
	}
	p := filepath.Join(root, name)
	st, err := os.Lstat(p)
	if err != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		return "", errors.New("工作区不存在或权限不符")
	}
	// fnOS can expose TRIM_PKGVAR through /var/apps/<id>/var, a link to a
	// volume. Use the physical directory so the app-server cwd check agrees.
	physical, err := filepath.EvalSymlinks(p)
	if err != nil || !filepath.IsAbs(physical) || filepath.Base(physical) != name {
		return "", errors.New("无法解析应用工作目录，请检查存储空间")
	}
	return physical, nil
}
func (a *console) projectAPI(w http.ResponseWriter, r *http.Request, uid string) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if r.Method == http.MethodGet {
		roots, err := authorizedRoots(ctx, uid)
		if err != nil {
			issue(w, 503, err.Error())
			return
		}
		reply(w, 200, map[string]any{"roots": roots})
		return
	}
	var req struct {
		Path string `json:"path"`
	}
	if !decode(w, r, &req) {
		return
	}
	if !filepath.IsAbs(req.Path) || len(req.Path) > 3072 {
		issue(w, 400, "请输入飞牛目录的完整绝对路径，如 /vol1/1000/projects/demo")
		return
	}
	home, _, err := a.userPaths(uid)
	if err != nil {
		issue(w, 500, "无法准备应用私有目录")
		return
	}
	p := req.Path
	if r.Method == http.MethodPost {
		p, err = checkExternal(ctx, uid, p, false)
		if err != nil {
			issue(w, 403, err.Error())
			return
		}
	}
	if r.Method == http.MethodDelete {
		a.activityMu.Lock()
		defer a.activityMu.Unlock()
		if a.workspaceBusy(uid, p) {
			issue(w, 409, "目录使用中，请先结束终端或停止对话回复")
			return
		}
	}
	a.bookmarkMu.Lock()
	defer a.bookmarkMu.Unlock()
	paths, err := readBookmarks(home)
	if err != nil {
		issue(w, 500, err.Error())
		return
	}
	i := slices.Index(paths, p)
	if r.Method == http.MethodDelete {
		if i >= 0 {
			paths = slices.Delete(paths, i, i+1)
		}
	} else if i < 0 {
		if len(paths) >= 64 {
			issue(w, 409, "已保存 64 个 NAS 路径，请先移除不用的记录")
			return
		}
		paths = append(paths, p)
	}
	if err = writePrivateJSON(bookmarkFile(home), paths); err != nil {
		issue(w, 500, "保存项目列表失败")
		return
	}
	reply(w, 200, map[string]any{"path": p, "paths": paths})
}
