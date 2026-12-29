package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"syscall"
	"unsafe"
)

const workspaceTrash = "workspace-trash"
const trashDirFlags = syscall.O_RDONLY | syscall.O_DIRECTORY | syscall.O_NOFOLLOW | syscall.O_CLOEXEC

// Keep each parent pinned and reject links, including links to other users.
func trashDirAt(parent *os.File, name string) (*os.File, error) {
	fd, err := syscall.Openat(int(parent.Fd()), name, trashDirFlags, 0)
	if err != nil {
		return nil, err
	}
	dir := os.NewFile(uintptr(fd), name)
	st, err := dir.Stat()
	if err == nil && st.Mode().Perm() != 0700 {
		err = syscall.EACCES
	}
	if err != nil {
		dir.Close()
		return nil, err
	}
	return dir, nil
}

// TRIM_PKGVAR may itself be a link on fnOS. From console-data onward all
// components must be real directories. Never create a missing user tree here.
func trashOwner(data, uid string) (*os.File, error) {
	if _, err := strconv.ParseUint(uid, 10, 32); err != nil {
		return nil, syscall.EACCES
	}
	base, err := os.OpenFile(data, trashDirFlags, 0)
	if err != nil {
		return nil, err
	}
	defer base.Close()
	users, err := trashDirAt(base, "users")
	if err != nil {
		return nil, err
	}
	defer users.Close()
	return trashDirAt(users, uid)
}

var errReadTrash = errors.New("无法读取工作区回收站，请检查应用存储")

// root is the workspaces path returned by userPaths. Only an absent trash
// directory under an accessible owner means an empty recycle bin.
func existingTrash(root string) (*os.File, error) {
	user := filepath.Dir(root)
	users := filepath.Dir(user)
	if filepath.Base(root) != "workspaces" || filepath.Base(users) != "users" {
		return nil, errReadTrash
	}
	owner, err := trashOwner(filepath.Dir(users), filepath.Base(user))
	if err != nil {
		return nil, errReadTrash
	}
	defer owner.Close()
	work, err := trashDirAt(owner, "workspaces")
	if err != nil {
		return nil, errReadTrash
	}
	work.Close()
	bin, err := trashDirAt(owner, workspaceTrash)
	if errors.Is(err, syscall.ENOENT) {
		return nil, nil
	}
	if err != nil {
		return nil, errReadTrash
	}
	return bin, nil
}

// Old conversations refer to a workspace by name. Even a malformed or
// inaccessible entry must reserve its name until storage is repaired.
func nameInTrash(root, name string) bool {
	if !workspaceName.MatchString(name) {
		return true
	}
	bin, err := existingTrash(root)
	if err != nil || bin == nil {
		return err != nil
	}
	defer bin.Close()
	dir, err := trashDirAt(bin, name)
	if err == nil {
		dir.Close()
	}
	return !errors.Is(err, syscall.ENOENT)
}

func trashedNames(root string) ([]string, error) {
	names := []string{}
	bin, err := existingTrash(root)
	if err != nil || bin == nil {
		return names, err
	}
	defer bin.Close()
	entries, err := bin.Readdirnames(-1)
	if err != nil {
		return nil, errReadTrash
	}
	for _, name := range entries {
		if name == "default" || !workspaceName.MatchString(name) {
			continue
		}
		dir, err := trashDirAt(bin, name)
		switch err {
		case nil:
			dir.Close()
			names = append(names, name)
		case syscall.ENOENT, syscall.ENOTDIR, syscall.ELOOP, syscall.EACCES:
			// Disappeared during refresh, or not a restorable private directory.
		default:
			return nil, errReadTrash
		}
	}
	sort.Strings(names)
	return names, nil
}

// Linux/amd64's frozen syscall package omits renameat2. Never fall back to a
// check followed by os.Rename: a new (even empty) directory could be lost.
func moveWorkspace(owner *os.File, name string, restore bool) error {
	if runtime.GOOS != "linux" || runtime.GOARCH != "amd64" {
		return syscall.ENOSYS
	}
	from, to := "workspaces", workspaceTrash
	if restore {
		from, to = to, from
	}
	src, err := trashDirAt(owner, from)
	if err != nil {
		return err
	}
	defer src.Close()
	entry, err := trashDirAt(src, name)
	if err != nil {
		return err
	}
	defer entry.Close()
	if !restore {
		if err := syscall.Mkdirat(int(owner.Fd()), to, 0700); err != nil && !errors.Is(err, syscall.EEXIST) {
			return err
		}
	}
	dst, err := trashDirAt(owner, to)
	if err != nil {
		return err
	}
	defer dst.Close()
	// The trailing slash additionally requires a directory at rename time.
	oldName, err := syscall.BytePtrFromString(name + "/")
	if err != nil {
		return err
	}
	newName, err := syscall.BytePtrFromString(name)
	if err != nil {
		return err
	}
	const sysRenameat2, renameNoreplace = 316, 1
	_, _, errno := syscall.Syscall6(sysRenameat2, src.Fd(), uintptr(unsafe.Pointer(oldName)), dst.Fd(), uintptr(unsafe.Pointer(newName)), renameNoreplace, 0)
	if errno != 0 {
		return errno
	}
	return nil
}

// The caller holds activityMu through the busy check and filesystem change.
func (a *console) trashAPI(w http.ResponseWriter, r *http.Request, uid string) {
	restore := r.Method == http.MethodPost
	if !restore && r.Method != http.MethodDelete {
		issue(w, 405, "不支持的工作区操作")
		return
	}
	var raw json.RawMessage
	if !decode(w, r, &raw) {
		return
	}
	// decode already checked the JSON syntax. Require exactly one lowercase
	// name key; struct decoding would accept duplicates and case aliases.
	d := json.NewDecoder(bytes.NewReader(raw))
	obj, _ := d.Token()
	key, _ := d.Token()
	var name string
	if obj != json.Delim('{') || key != "name" || d.Decode(&name) != nil || d.More() || !workspaceName.MatchString(name) {
		issue(w, 400, "请指定一个有效的私有工作区名称")
		return
	}
	if name == "default" {
		issue(w, 400, "默认工作区受保护，不能移入或移出回收站")
		return
	}
	if a.workspaceBusy(uid, name) {
		issue(w, 409, "工作区正在使用，请先结束终端或停止对话回复")
		return
	}
	owner, err := trashOwner(a.data, uid)
	if err == nil {
		defer owner.Close()
		err = moveWorkspace(owner, name, restore)
	}
	switch {
	case errors.Is(err, syscall.ENOENT):
		issue(w, 404, "未找到该私有工作区，请刷新后重试")
	case errors.Is(err, syscall.EEXIST), errors.Is(err, syscall.ENOTEMPTY):
		issue(w, 409, "目标位置已存在同名项目，不能覆盖")
	case errors.Is(err, syscall.ENOTDIR), errors.Is(err, syscall.ELOOP), errors.Is(err, syscall.EACCES):
		issue(w, 400, "只能移动权限正确的私有工作区，不能操作链接或文件")
	case err != nil:
		issue(w, 500, "无法安全移动工作区，请检查应用存储")
	default:
		if restore {
			a.event(uid, "已恢复工作区 "+name)
		} else {
			a.event(uid, "已移入回收站："+name)
		}
		reply(w, 200, map[string]any{"ok": true, "name": name})
	}
}
