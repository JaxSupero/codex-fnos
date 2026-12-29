package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

// No cached credentials, grants or ACL decisions. The UID is supplied by adminUID.
func authorizedRoots(ctx context.Context, uid string) ([]string, error) {
	return localFolders().list(ctx, uid)
}

func checkExternal(ctx context.Context, uid, absolute string, writable bool) (string, error) {
	return localFolders().resolve(ctx, uid, absolute, writable)
}

type folderGateway struct {
	client *http.Client
	root   string // filesystem root, replaced by a disposable volume tree in tests
}

func localFolders() folderGateway {
	return folderGateway{root: "/", client: &http.Client{
		Timeout:       5 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", "/var/run/trim_open_gateway_apiscope.socket")
			},
		},
	}}
}

const folderAPIHelp = "飞牛文件授权或 ACL 接口不可用，请确认 fnOS 版本不低于 1.2.0401，检查应用接口权限并重启应用"

func (g folderGateway) call(ctx context.Context, method string, data, out any) error {
	token := strings.TrimSpace(os.Getenv("TRIM_API_TOKEN"))
	if token == "" {
		return errors.New("飞牛未提供应用授权凭据，请更新 fnOS 后从应用中心重启应用")
	}
	body, err := json.Marshal(map[string]any{
		"reqId": strconv.FormatInt(time.Now().UnixNano(), 10), "req": method,
		"appName": "codex-nas", "data": data,
	})
	if err != nil {
		return errors.New(folderAPIHelp)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost/api/v1/trimapp", bytes.NewReader(body))
	if err != nil {
		return errors.New(folderAPIHelp)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := g.client.Do(req)
	if err != nil {
		return errors.New("无法连接飞牛文件授权网关，请检查系统版本与服务状态后重试")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return errors.New(folderAPIHelp)
	}
	const limit = 2 << 20
	raw, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	var env struct {
		Code *int            `json:"code"`
		Data json.RawMessage `json:"data"`
	}
	if err != nil || len(raw) > limit || !utf8.Valid(raw) || json.Unmarshal(raw, &env) != nil ||
		env.Code == nil || *env.Code != 0 || json.Unmarshal(env.Data, out) != nil {
		return errors.New(folderAPIHelp)
	}
	return nil
}

// Only ordinary data directories on fnOS volumes, never a whole volume,
// private package trees (@appdata, @apphome, ...) or credential directories.
func cleanVolumeDir(raw string) string {
	if !filepath.IsAbs(raw) || len(raw) >= 4096 || !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return ""
	}
	for _, part := range strings.Split(raw, "/") {
		switch strings.ToLower(part) {
		case "..", ".ssh", ".gnupg", ".aws", ".kube", ".docker", ".codex", ".config", ".snapshots", "#recycle":
			return ""
		}
	}
	clean := filepath.Clean(raw)
	parts := strings.Split(clean[1:], "/")
	id, ok := strings.CutPrefix(parts[0], "vol")
	if !ok || id == "" || id[0] == '0' || len(parts) < 2 {
		return ""
	}
	if _, err := strconv.ParseUint(id, 10, 32); err != nil {
		return ""
	}
	top := parts[1]
	if strings.HasPrefix(top, ".") || top == "lost+found" ||
		(strings.HasPrefix(top, "@") && !(top == "@appshare" && len(parts) >= 3)) {
		return ""
	}
	return clean
}

// Linux O_PATH needs only search access on ancestors. O_NOFOLLOW on every
// component rejects links even at the grant boundary. Never change server cwd.
func (g folderGateway) accessible(clean string, writable bool) bool {
	const flags = 0x200000 | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC
	fd, err := syscall.Open(g.root, flags, 0)
	if err != nil {
		return false
	}
	for _, part := range strings.Split(clean[1:], "/") {
		next, err := syscall.Openat(fd, part, flags, 0)
		syscall.Close(fd)
		if err != nil {
			return false
		}
		fd = next
	}
	defer syscall.Close(fd)
	mode := uint32(4 | 1) // R_OK | X_OK for the package identity, including filesystem ACLs
	if writable {
		mode |= 2 // W_OK
	}
	return syscall.Faccessat(fd, ".", mode, 0) == nil
}

func (g folderGateway) grants(ctx context.Context, uid string) (uint64, map[string]bool, error) {
	id, err := strconv.ParseUint(uid, 10, 32)
	if err != nil || id == 0 || id == 1<<32-1 {
		return 0, nil, errors.New("无法确认飞牛用户身份，请从飞牛桌面重新登录")
	}
	roots := make(map[string]bool)
	// Personal and shared grants are independent. An unavailable scope must
	// not invalidate an explicit grant returned by the other one. Neither
	// source overrides the mandatory per-UID ACL and filesystem checks.
	var grantErr error
	for _, query := range []struct {
		method string
		data   map[string]uint64
	}{
		{"trim.file.getUserAccessibleFolders", map[string]uint64{"uid": id}},
		{"trim.file.getSharedAccessibleFolders", map[string]uint64{}},
	} {
		var result struct {
			Paths []string `json:"paths"`
		}
		if err := g.call(ctx, query.method, query.data, &result); err != nil {
			grantErr = err
			continue
		}
		if result.Paths == nil {
			grantErr = errors.New(folderAPIHelp)
			continue
		}
		for _, path := range result.Paths {
			if root := cleanVolumeDir(path); root != "" {
				roots[root] = true
			}
		}
	}
	if len(roots) == 0 && grantErr != nil {
		return 0, nil, grantErr
	}
	return id, roots, nil
}

type folderACL struct {
	Path     string `json:"path"`
	Readable bool   `json:"readable"`
	Writable bool   `json:"writable"`
}

func (g folderGateway) permissions(ctx context.Context, id uint64, paths []string) (map[string]folderACL, error) {
	var rows []folderACL
	data := map[string]any{"uid": id, "path": paths}
	if err := g.call(ctx, "trim.file.checkUserACL", data, &rows); err != nil {
		return nil, err
	}
	byPath := make(map[string]folderACL, len(rows))
	for _, row := range rows {
		byPath[row.Path] = row
	}
	if len(rows) != len(paths) {
		return nil, errors.New(folderAPIHelp)
	}
	for _, path := range paths {
		if _, ok := byPath[path]; !ok {
			return nil, errors.New(folderAPIHelp)
		}
	}
	return byPath, nil
}

func (g folderGateway) list(ctx context.Context, uid string) ([]string, error) {
	id, roots, err := g.grants(ctx, uid)
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(roots))
	for root := range roots {
		paths = append(paths, root)
	}
	if len(paths) == 0 {
		return paths, nil
	}
	acl, err := g.permissions(ctx, id, paths)
	if err != nil {
		return nil, err
	}
	visible := make([]string, 0, len(paths))
	for _, path := range paths {
		if acl[path].Readable && g.accessible(path, false) {
			visible = append(visible, path)
		}
	}
	sort.Strings(visible)
	return visible, nil
}

func (g folderGateway) resolve(ctx context.Context, uid, absolute string, writable bool) (string, error) {
	path := cleanVolumeDir(absolute)
	if path == "" {
		return "", errors.New("请输入飞牛数据卷内的普通目录绝对路径（如 /vol1/1000/项目），不能包含 ..、系统或敏感目录")
	}
	id, roots, err := g.grants(ctx, uid)
	if err != nil {
		return "", err
	}
	// Check exact path components, not a prefix. Only the target needs read ACL.
	for p := path; !roots[p]; p = filepath.Dir(p) {
		if p == "/" {
			return "", errors.New("目录未获授权，请在飞牛中将该目录或其上级目录授权给本应用")
		}
	}
	acl, err := g.permissions(ctx, id, []string{path})
	if err != nil {
		return "", err
	}
	if !acl[path].Readable {
		return "", errors.New("目录不存在或当前用户无读取权限，请检查路径及飞牛文件权限")
	}
	if writable && !acl[path].Writable {
		return "", errors.New("当前用户无写入权限，请在飞牛中授予该目录读写权限")
	}
	if !g.accessible(path, writable) {
		return "", errors.New("应用无法访问目录，请使用存在且不含软链接的真实目录，并检查应用账号的进入、读取及所需写入权限")
	}
	return path, nil
}
