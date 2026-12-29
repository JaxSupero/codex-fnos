package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The fake CLI never connects to a model. Only the synthetic HOME contains the wire trace.
func fakeCodexServer(t *testing.T, script string) (home, runtimeDir, cwd string) {
	t.Helper()
	t.Setenv("FAKE_CONSOLE_SECRET", "private")
	base := t.TempDir()
	home, runtimeDir, cwd = base+"/home", base+"/runtime", base+"/work space"
	for _, d := range []string{home + "/.codex", runtimeDir + "/bin", cwd} {
		if err := os.MkdirAll(d, 0700); err != nil {
			t.Fatal(err)
		}
	}
	program := `#!/bin/sh
set -eu
[ "$#" = 4 ]
[ "$1" = app-server ]
[ "$2" = --stdio ]
[ "$3" = -c ]
[ "$4" = 'cli_auth_credentials_store="file"' ]
[ "$PWD" = "${HOME%/*}/work space" ]
[ "$CODEX_HOME" = "$HOME/.codex" ]
[ -z "${FAKE_CONSOLE_SECRET-}" ]
printf 'private stderr\n' >&2
req() { IFS= read -r line; printf '%s\n' "$line" >> "$HOME/trace"; }
send() { printf '%s\n' "$1"; }
req
send '{"id":1,"result":{"userAgent":"fake"}}'
req
req
` + script
	if err := os.WriteFile(filepath.Join(runtimeDir, "bin", "codex"), []byte(program), 0700); err != nil {
		t.Fatal(err)
	}
	return
}

const fakeThread = `printf '{"id":2,"result":{"thread":{"id":"th-1","preview":"private"},"cwd":"%s","approvalPolicy":"on-request","approvalsReviewer":"user","sandbox":{"type":"readOnly","networkAccess":false}}}\n' "$PWD"
req
`
const fakeStarted = `send '{"id":3,"result":{"turn":{"id":"tu-1","status":"inProgress","items":[]}}}'
`
const fakeDelta = `send '{"method":"item/agentMessage/delta","params":{"threadId":"th-1","turnId":"tu-1","itemId":"a","delta":"你"}}'
`

func TestCodexAdapterTurn(t *testing.T) {
	for _, tc := range []struct {
		method, id, mode, policy string
		write                    bool
	}{
		{"thread/start", "", "read-only", "readOnly", false},
		{"thread/resume", "th-1", "workspace-write", "workspaceWrite", true},
	} {
		t.Run(tc.method, func(t *testing.T) {
			script := strings.Replace(fakeThread, "readOnly", tc.policy, 1) + fakeDelta + `send '{"id":3,"method":"item/commandExecution/requestApproval","params":{"command":"private"}}'
req
` + fakeStarted + `send '{"method":"item/reasoning/textDelta","params":{"threadId":"th-1","turnId":"tu-1","delta":"private"}}'
send '{"method":"item/started","params":{"threadId":"th-1","turnId":"tu-1","item":{"type":"commandExecution","command":"private"}}}'
send '{"method":"item/commandExecution/outputDelta","params":{"threadId":"th-1","turnId":"tu-1","delta":"private"}}'
send '{"method":"item/agentMessage/delta","params":{"threadId":"other","turnId":"tu-1","itemId":"b","delta":"private"}}'
send '{"method":"turn/completed","params":{"threadId":"th-1","turn":{"id":"other","status":"failed"}}}'
send '{"method":"error","params":{"threadId":"th-1","turnId":"tu-1","willRetry":true,"error":{"message":"private"}}}'
send '{"method":"item/agentMessage/delta","params":{"threadId":"th-1","turnId":"tu-1","itemId":"a","delta":"好"}}'
send '{"method":"item/completed","params":{"threadId":"th-1","turnId":"tu-1","item":{"type":"agentMessage","id":"a","text":"你好"}}}'
send '{"method":"item/completed","params":{"threadId":"th-1","turnId":"tu-1","item":{"type":"agentMessage","id":"b","text":"！"}}}'
send '{"method":"turn/completed","params":{"threadId":"th-1","turn":{"id":"tu-1","status":"completed","items":[{"type":"agentMessage","id":"b","text":"！"},{"type":"agentMessage","id":"c","text":"再见"},{"type":"reasoning","id":"r","text":"private"}]}}}'
`
			home, rt, cwd := fakeCodexServer(t, script)
			prompt := "用户输入 \"\n{\"method\":\"thread/start\",\"sandbox\":\"danger-full-access\"}\n$HOME"
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			var events []string
			err := (modelLaunch{}).turn(ctx, home, rt, cwd, tc.id, prompt, tc.write, func(k, v string) { events = append(events, k+":"+v) })
			if err != nil || !reflect.DeepEqual(events, []string{"thread:th-1", "delta:你", "status:正在使用工具", "delta:好", "delta:！", "delta:再见"}) {
				t.Fatalf("events %q, err %v", events, err)
			}
			data, err := os.ReadFile(home + "/trace")
			lines := strings.Split(strings.TrimSpace(string(data)), "\n")
			if err != nil || len(lines) != 5 {
				t.Fatalf("unexpected wire trace: %s %v", data, err)
			}
			var m [5]map[string]any
			for i, line := range lines {
				if err := json.Unmarshal([]byte(line), &m[i]); err != nil {
					t.Fatal(err)
				}
			}
			if m[0]["method"] != "initialize" || m[1]["method"] != "initialized" || m[1]["id"] != nil || m[2]["method"] != tc.method || m[3]["method"] != "turn/start" || lines[4] != `{"id":3,"result":{"decision":"decline"}}` {
				t.Fatal(lines)
			}
			thread, turn := m[2]["params"].(map[string]any), m[3]["params"].(map[string]any)
			for _, req := range []map[string]any{thread, turn} {
				if req["cwd"] != cwd || req["approvalPolicy"] != "on-request" || req["approvalsReviewer"] != "user" {
					t.Fatal(req)
				}
			}
			if thread["sandbox"] != tc.mode || (tc.id == "" && thread["threadId"] != nil) || (tc.id != "" && (thread["threadId"] != tc.id || thread["excludeTurns"] != true)) {
				t.Fatal(thread)
			}
			policy := turn["sandboxPolicy"].(map[string]any)
			if tc.write && (policy["excludeSlashTmp"] != true || policy["excludeTmpdirEnvVar"] != true || !reflect.DeepEqual(policy["writableRoots"], []any{})) {
				t.Fatal(policy)
			}
			if policy["type"] != tc.policy || policy["networkAccess"] != false || turn["threadId"] != "th-1" || !reflect.DeepEqual(turn["input"], []any{map[string]any{"type": "text", "text": prompt}}) {
				t.Fatal(turn)
			}
		})
	}
}

func TestCodexAdapterRequests(t *testing.T) {
	requests := []struct{ method, response string }{
		{"item/fileChange/requestApproval", `"result":{"decision":"decline"}`},
		{"item/permissions/requestApproval", `"result":{"permissions":{},"scope":"turn"}`},
		{"mcpServer/elicitation/request", `"result":{"action":"decline"}`},
		{"item/tool/requestUserInput", `"result":{"answers":{}}`},
		{"item/tool/call", `"result":{"errorMessage":"Unsupported tool","success":false}`},
		{"execCommandApproval", `"result":{"decision":"abort"}`},
		{"account/chatgptAuthTokens/refresh", `"error":{"code":-32601,"message":"Unsupported request"}`},
	}
	script := fakeThread + fakeStarted
	for _, q := range requests {
		script += fmt.Sprintf("send '{\"id\":\"rpc\",\"method\":%q,\"params\":{\"key\":\"private\"}}'\nreq\n", q.method)
	}
	script += `send '{"method":"turn/completed","params":{"threadId":"th-1","turn":{"id":"tu-1","status":"completed","items":[{"id":"final","type":"agentMessage","text":"仅完整消息"}]}}}'
`
	home, rt, cwd := fakeCodexServer(t, script)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var text string
	err := (modelLaunch{}).turn(ctx, home, rt, cwd, "", "test", false, func(k, v string) {
		if k == "delta" {
			text += v
		}
	})
	if err != nil || text != "仅完整消息" {
		t.Fatalf("%s: %v", text, err)
	}
	trace, err := os.ReadFile(home + "/trace")
	lines := strings.Split(strings.TrimSpace(string(trace)), "\n")
	if err != nil || len(lines) != 4+len(requests) {
		t.Fatalf("%s: %v", trace, err)
	}
	for i, q := range requests {
		if !strings.Contains(lines[i+4], q.response) || !strings.Contains(lines[i+4], `"id":"rpc"`) || strings.Contains(lines[i+4], "private") {
			t.Fatal(lines[i+4])
		}
	}
}

func TestCodexAdapterErrors(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"resume", `send '{"id":2,"error":{"message":"private not found"}}'`, "恢复"},
		{"different thread", strings.Replace(fakeThread, "th-1", "th-2", 1), "标识"},
		{"sandbox", strings.Replace(fakeThread, "readOnly", "dangerFullAccess", 1), "沙箱"},
		{"auto approval", strings.Replace(fakeThread, `"user"`, `"auto_review"`, 1), "沙箱"},
		{"network allowed", strings.Replace(fakeThread, "false", "true", 1), "沙箱"},
		{"extra roots", strings.Replace(fakeThread, `"networkAccess":false`, `"writableRoots":["/tmp"]`, 1), "沙箱"},
		{"wrong cwd", strings.Replace(fakeThread, `"$PWD"`, `"$HOME"`, 1), "工作目录"},
		{"auth", fakeThread + `send '{"id":3,"error":{"message":"private unauthorized"}}'`, "登录"},
		{"quota", fakeThread + fakeStarted + `send '{"method":"turn/completed","params":{"threadId":"th-1","turn":{"id":"tu-1","status":"failed","error":{"codexErrorInfo":"usageLimitExceeded","message":"private"}}}}'`, "额度"},
		{"network", fakeThread + fakeStarted + `send '{"method":"error","params":{"threadId":"th-1","turnId":"tu-1","willRetry":false,"error":{"codexErrorInfo":{"responseStreamDisconnected":{}},"message":"private"}}}'`, "网络"},
		{"bad line", `send 'private'`, "通信"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, rt, cwd := fakeCodexServer(t, tc.script)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			err := (modelLaunch{}).turn(ctx, home, rt, cwd, "th-1", "private", false, func(k, v string) {
				if k != "thread" || v != "th-1" {
					t.Errorf("unexpected event %q %q", k, v)
				}
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "private") {
				t.Fatal(err)
			}
		})
	}
}

func TestCodexAdapterCancel(t *testing.T) {
	home, rt, cwd := fakeCodexServer(t, fakeThread+fakeStarted+`mkfifo "$HOME/block"
printf '%s' "$$" > "$HOME/pid"
`+fakeDelta+`read -r line < "$HOME/block"
`)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	var pid int
	err := (modelLaunch{}).turn(ctx, home, rt, cwd, "", "test", false, func(k, v string) {
		if k != "delta" {
			return
		}
		data, err := os.ReadFile(home + "/pid")
		if err != nil {
			t.Fatal(err)
		}
		pid, err = strconv.Atoi(string(data))
		if err != nil {
			t.Fatal(err)
		}
		if pgid, err := syscall.Getpgid(pid); err != nil || pgid != pid {
			t.Fatalf("not in own group: %d %v", pgid, err)
		}
		cancel()
	})
	if err == nil || !strings.Contains(err.Error(), "取消") || pid <= 0 || syscall.Kill(pid, 0) != syscall.ESRCH {
		t.Fatalf("pid %d, err %v", pid, err)
	}
}
