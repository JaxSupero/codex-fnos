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
	"strings"
	"testing"
)

type folderTransport func(*http.Request) (*http.Response, error)

func (f folderTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFolderAccess(t *testing.T) {
	t.Setenv("TRIM_API_TOKEN", "synthetic")
	ctx := context.Background()
	const personal = "/vol1/1000/我的 项目"
	const nested = personal + "/ 资料/代码 A "
	const shared = "/vol2/@appshare/共享"
	const denied = "/vol1/1000/未授权读取"
	const outside = personal + "副本"
	const link = personal + "/链接"
	const badRoot = "/vol1/1000/另一个链接"
	base := t.TempDir()
	for _, p := range []string{nested, shared, denied + "/可读", outside + "/child"} {
		if err := os.MkdirAll(filepath.Join(base, p), 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range []string{link, badRoot} {
		if err := os.Symlink(filepath.Join(base, outside), filepath.Join(base, p)); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(base, personal, "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(base, "vol1"), 0100); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(filepath.Join(base, "vol1"), 0700)
	user := []string{personal + "/", denied, badRoot, "/", "/etc", "/vol1/@appdata/private"}
	common := []string{personal, shared, shared + "/.", "/vol1/missing"}
	read, write := true, true
	var aclPaths []string
	g := localFolders()
	g.root = base
	g.client.Transport = folderTransport(func(r *http.Request) (*http.Response, error) {
		defer r.Body.Close()
		var q struct {
			Req, AppName, ReqID string
			Data                struct {
				UID  uint64
				Path []string
			}
		}
		if r.Method != "POST" || r.URL.String() != "http://localhost/api/v1/trimapp" ||
			r.Header.Get("Authorization") != "Bearer synthetic" || r.Header.Get("Content-Type") != "application/json" ||
			json.NewDecoder(r.Body).Decode(&q) != nil || q.AppName != "codex-nas" || q.ReqID == "" {
			t.Fatal("invalid gateway request")
		}
		var data any
		switch q.Req {
		case "trim.file.getUserAccessibleFolders":
			if q.Data.UID != 1000 {
				t.Fatal("wrong user UID")
			}
			data = map[string]any{"paths": user}
		case "trim.file.getSharedAccessibleFolders":
			if q.Data.UID != 0 {
				t.Fatal("unexpected shared UID")
			}
			data = map[string]any{"paths": common}
		case "trim.file.checkUserACL":
			if q.Data.UID != 1000 || len(q.Data.Path) == 0 {
				t.Fatal("invalid ACL query")
			}
			aclPaths = q.Data.Path
			var rows []folderACL
			for _, p := range aclPaths {
				rows = append(rows, folderACL{p, read && p != denied, write})
			}
			slices.Reverse(rows)
			data = rows
		default:
			t.Fatal("unexpected API")
		}
		b, _ := json.Marshal(map[string]any{"code": 0, "data": data})
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(string(b)))}, nil
	})
	got, err := g.list(ctx, "1000")
	if err != nil || !slices.Equal(got, []string{personal, shared}) || len(aclPaths) != 5 {
		t.Fatalf("filtered roots: %v %v", got, err)
	}
	check := func(input string, writable bool, want string) {
		t.Helper()
		got, err := g.resolve(ctx, "1000", input, writable)
		if got != want || (err == nil) != (want != "") {
			t.Fatalf("resolve %q writable=%t: %q %v", input, writable, got, err)
		}
	}
	check(shared, true, shared)
	check(denied, false, "")
	check(denied+"/可读", false, denied+"/可读")
	check(nested+"//./", true, nested)
	if !slices.Equal(aclPaths, []string{nested}) {
		t.Fatal("ACL must check exact target")
	}
	write = false
	check(nested, false, nested)
	check(nested, true, "")
	read, write = false, true
	check(nested, true, "")
	read = true
	for _, bad := range []string{outside, link, link + "/child", badRoot + "/child", personal + "/file", personal + "/missing", personal + "/../我的 项目"} {
		check(bad, false, "")
	}
	user, common = []string{}, []string{}
	check(nested, false, "")
	if got, err := g.list(ctx, "1000"); err != nil || got == nil || len(got) != 0 {
		t.Fatal("expected empty list")
	}
}

func TestSensitiveVolumePaths(t *testing.T) {
	for _, p := range []string{"", "/", "vol1/a", "/vol1", "/etc", "/proc/self", "/root", "/var/apps/app", "/vol1x/data", "/vol1/@apphome/name", "/vol2/@appdata/codex-nas", "/vol1/.snapshots", "/vol1/home/.ssh", "/vol1/1000/.codex", "/vol1/a/../b", "/vol1/a\x00b", "/vol1/a\nb"} {
		if cleanVolumeDir(p) != "" {
			t.Errorf("accepted %q", p)
		}
	}
}

func TestFolderAPIFailsClosed(t *testing.T) {
	ctx := context.Background()
	const target = "/vol1/1000/数据"
	t.Setenv("TRIM_API_TOKEN", "")
	if roots, err := authorizedRoots(ctx, "1000"); err == nil || len(roots) != 0 {
		t.Fatal("accepted missing credentials")
	}
	if p, err := checkExternal(ctx, "1000", target, false); err == nil || p != "" {
		t.Fatal("resolved without credentials")
	}
	t.Setenv("TRIM_API_TOKEN", "synthetic")
	g := localFolders()
	g.root = t.TempDir()
	for _, failure := range []struct {
		status int
		body   string
	}{
		{0, "private"}, {403, `{"code":0,"data":{"paths":[]}}`}, {200, `{"code":200003,"msg":"private","data":{"paths":[]}}`},
		{200, `{"data":{"paths":[]}}`}, {200, `{"code":0,"data":{}}`}, {200, `{"code":0,"data":[{"path":"private","readable":true}]}`},
	} {
		g.client.Transport = folderTransport(func(*http.Request) (*http.Response, error) {
			if failure.status == 0 {
				return nil, errors.New(failure.body)
			}
			return &http.Response{StatusCode: failure.status, Body: io.NopCloser(strings.NewReader(failure.body))}, nil
		})
		if roots, err := g.list(ctx, "1000"); err == nil || roots != nil || strings.Contains(err.Error(), "private") {
			t.Fatal("unexpected grant or leaked error")
		}
		if acl, err := g.permissions(ctx, 1000, []string{target}); err == nil || acl != nil || strings.Contains(err.Error(), "private") {
			t.Fatal("unexpected ACL or leaked error")
		}
	}
}
