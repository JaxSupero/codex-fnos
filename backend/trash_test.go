package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const trashUID = "60821"

func trashPaths(t *testing.T, a *console, uid string) (root, bin string) {
	t.Helper()
	_, root, err := a.userPaths(uid)
	if err != nil {
		t.Fatal(err)
	}
	return root, filepath.Join(filepath.Dir(root), "workspace-trash")
}

func trashAction(t *testing.T, a *console, uid, method, name string, status int) {
	t.Helper()
	route := "workspaces"
	if method == "POST" {
		route += "/restore"
	}
	raw := chatRequest(t, a, uid, method, route, map[string]string{"name": name}, status)
	var result map[string]any
	if json.Unmarshal(raw, &result) != nil || strings.Contains(string(raw), a.data) {
		t.Fatal("invalid response or leaked path")
	}
	if status == 200 {
		if len(result) != 2 || result["ok"] != true || result["name"] != name {
			t.Fatal("wrong workspace response")
		}
	} else if msg, _ := result["error"].(string); msg == "" {
		t.Fatal("missing error message")
	}
}

func checkTrashNames(t *testing.T, root string, want ...string) {
	t.Helper()
	if got, err := trashedNames(root); err != nil || got == nil || !slices.Equal(got, want) {
		t.Fatalf("trash: got %#v, %v; want %v", got, err, want)
	}
}

func TestTrashRoundTrip(t *testing.T) {
	a := fixtureConsole(t)
	root, bin := trashPaths(t, a, trashUID)
	checkTrashNames(t, root)
	const name = "Z-test_2"
	if nameInTrash(root, name) {
		t.Fatal("unexpected reservation before first move")
	}
	for _, project := range []string{name, "A"} {
		chatRequest(t, a, trashUID, "POST", "workspaces", map[string]string{"name": project}, 201)
	}
	src := filepath.Join(root, name)
	file := filepath.Join(src, "notes")
	if err := os.WriteFile(file, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(src)
	if err != nil {
		t.Fatal(err)
	}
	trashAction(t, a, trashUID, "DELETE", name, 200)
	trashAction(t, a, trashUID, "DELETE", "A", 200)
	checkTrashNames(t, root, "A", name)
	if st, err := os.Lstat(bin); err != nil || !st.IsDir() || st.Mode().Perm() != 0700 {
		t.Fatal("trash is not private")
	}
	if _, err := os.Lstat(src); !os.IsNotExist(err) || !nameInTrash(root, name) {
		t.Fatal("deleted workspace must be hidden but its name reserved")
	}
	if st, err := os.Stat(filepath.Join(bin, name)); err != nil || !os.SameFile(st, before) {
		t.Fatal("expected a directory move")
	}
	// A fresh console must still protect existing conversations by name.
	b := &console{ctx: a.ctx, data: a.data}
	req := map[string]string{"name": name}
	chatRequest(t, b, trashUID, "POST", "workspaces", req, 409)
	const other = "60822"
	otherRoot, _ := trashPaths(t, b, other)
	checkTrashNames(t, otherRoot)
	trashAction(t, b, other, "POST", name, 404)
	chatRequest(t, b, other, "POST", "workspaces", req, 201)
	trashAction(t, b, trashUID, "POST", name, 200)
	trashAction(t, b, trashUID, "POST", name, 404)
	checkTrashNames(t, root, "A")
	if st, err := os.Stat(src); err != nil || !os.SameFile(before, st) || nameInTrash(root, name) {
		t.Fatal("did not restore the original directory")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "original" {
		t.Fatal("workspace contents changed")
	}
	if _, err := os.Stat(filepath.Join(otherRoot, name, "notes")); !os.IsNotExist(err) {
		t.Fatal("files crossed uid boundary")
	}
}

func TestTrashNoOverwrite(t *testing.T) {
	a := fixtureConsole(t)
	root, bin := trashPaths(t, a, trashUID)
	for _, p := range []string{bin, filepath.Join(root, "clash"), filepath.Join(bin, "clash")} {
		if err := privateDir(p); err != nil {
			t.Fatal(err)
		}
	}
	// Even an empty destination must not be replaced (plain rename would).
	for _, method := range []string{"DELETE", "POST"} {
		trashAction(t, a, trashUID, method, "clash", 409)
		for _, parent := range []string{root, bin} {
			if _, err := os.Stat(filepath.Join(parent, "clash")); err != nil {
				t.Fatal("a conflicting workspace disappeared")
			}
		}
	}
	// A dangling link is still a destination, not an available name.
	dest := filepath.Join(root, "saved")
	if err := os.Symlink("missing", dest); err != nil {
		t.Fatal(err)
	}
	if err := privateDir(filepath.Join(bin, "saved")); err != nil {
		t.Fatal(err)
	}
	trashAction(t, a, trashUID, "POST", "saved", 409)
	if s, err := os.Readlink(dest); err != nil || s != "missing" {
		t.Fatal("restore overwrote a link")
	}
}

func TestTrashProtected(t *testing.T) {
	a := fixtureConsole(t)
	root, bin := trashPaths(t, a, trashUID)
	external := t.TempDir()
	if err := os.Chmod(external, 0700); err != nil {
		t.Fatal(err)
	}
	for _, parent := range []string{root, bin} {
		if err := privateDir(parent); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(external, filepath.Join(parent, "link")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(parent, "file"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		loose := filepath.Join(parent, "loose")
		if err := privateDir(loose); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(loose, 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, method := range []string{"DELETE", "POST"} {
		for _, name := range []string{"default", "", "../home", "a/b", "/vol1/60821/demo", external, "file", "link", "loose", strings.Repeat("a", 49)} {
			trashAction(t, a, trashUID, method, name, 400)
		}
		trashAction(t, a, trashUID, method, "missing", 404)
	}
	for _, raw := range []string{`{}`, `{"Name":"bad"}`, `{"name":"a","name":"b"}`, `{"name":"a","uid":"60822"}`} {
		chatRequest(t, a, trashUID, "DELETE", "workspaces", json.RawMessage(raw), 400)
	}
	checkTrashNames(t, root)
	if !nameInTrash(root, "link") || !nameInTrash(root, "file") {
		t.Fatal("malformed entries must reserve their names")
	}
	if _, err := os.Stat(filepath.Join(root, "default")); err != nil {
		t.Fatal("default was moved")
	}
	for _, parent := range []string{root, bin} {
		if target, err := os.Readlink(filepath.Join(parent, "link")); err != nil || target != external {
			t.Fatal("link was changed")
		}
	}
	if files, err := os.ReadDir(external); err != nil || len(files) != 0 {
		t.Fatal("external directory changed")
	}
}

func TestTrashLinkedParent(t *testing.T) {
	a := fixtureConsole(t)
	root, bin := trashPaths(t, a, trashUID)
	otherRoot, _ := trashPaths(t, a, "60822")
	if err := privateDir(filepath.Join(root, "mine")); err != nil {
		t.Fatal(err)
	}
	if err := privateDir(filepath.Join(otherRoot, "theirs")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(otherRoot, bin); err != nil {
		t.Fatal(err)
	}
	if _, err := trashedNames(root); err == nil || !nameInTrash(root, "unused") {
		t.Fatal("linked bin did not fail closed")
	}
	trashAction(t, a, trashUID, "DELETE", "mine", 400)
	trashAction(t, a, trashUID, "POST", "theirs", 400)
	if err := os.Symlink(filepath.Dir(otherRoot), filepath.Join(a.data, "users", "60823")); err != nil {
		t.Fatal(err)
	}
	trashAction(t, a, "60823", "DELETE", "theirs", 400)
	owner := filepath.Join(a.data, "users", "60824")
	if err := privateDir(owner); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(owner, "workspaces")
	if err := os.Symlink(otherRoot, linked); err != nil {
		t.Fatal(err)
	}
	if _, err := trashedNames(linked); err == nil || !nameInTrash(linked, "unused") {
		t.Fatal("linked workspace root did not fail closed")
	}
	trashAction(t, a, "60824", "DELETE", "theirs", 400)
	for _, p := range []string{filepath.Join(root, "mine"), filepath.Join(otherRoot, "theirs")} {
		if _, err := os.Stat(p); err != nil {
			t.Fatal("linked target changed")
		}
	}
}

func TestTrashBusy(t *testing.T) {
	a := fixtureConsole(t)
	root, _ := trashPaths(t, a, trashUID)
	if err := privateDir(filepath.Join(root, "busy")); err != nil {
		t.Fatal(err)
	}
	a.current = &session{uid: trashUID, info: sessionInfo{Active: true, Mode: "codex", Workspace: "busy"}}
	trashAction(t, a, trashUID, "DELETE", "busy", 409)
	a.current.info.Active = false
	job := &chatJob{}
	job.rec.ID, job.rec.Workspace, job.rec.Running = "fake", "busy", true
	a.chats.jobs = map[string]*chatJob{trashUID: job}
	trashAction(t, a, trashUID, "DELETE", "busy", 409)
	job.rec.Workspace = "other"
	trashAction(t, a, trashUID, "DELETE", "busy", 200)
	job.rec.Workspace = "busy"
	trashAction(t, a, trashUID, "POST", "busy", 409)
	checkTrashNames(t, root, "busy")
}
