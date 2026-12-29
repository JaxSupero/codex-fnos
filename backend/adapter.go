package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	codexThreadID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
	errCodexPipe  = errors.New("Codex 通信中断，请检查运行时和配置后重试")
)

type codexObject = map[string]any

type codexPacket struct {
	Method                    string
	ID, Params, Result, Error json.RawMessage
}

type codexPipe struct {
	ctx   context.Context
	in    *json.Encoder
	out   *bufio.Scanner
	early []codexPacket
}

// One private app-server per turn. The console already runs as the non-root app user.
func (m modelLaunch) turn(ctx context.Context, home, runtimeDir, cwd, threadID, prompt string, writable bool, emit func(kind, value string)) (err error) {
	if !filepath.IsAbs(cwd) || filepath.Clean(cwd) == "/" || !filepath.IsAbs(home) || !filepath.IsAbs(runtimeDir) {
		return errors.New("Codex 工作目录无效")
	}
	if threadID != "" && !codexThreadID.MatchString(threadID) {
		return errors.New("无法恢复对话，请新建对话")
	}
	defer func() {
		switch ctx.Err() {
		case context.Canceled:
			err = errors.New("对话已取消")
		case context.DeadlineExceeded:
			err = errors.New("等待 Codex 回复超时，请重试")
		}
	}()
	child, stop := context.WithCancel(ctx)
	defer stop()
	args := []string{"app-server", "--stdio", "-c", `cli_auth_credentials_store="file"`}
	args = append(args, m.flags()...)
	cmd := exec.CommandContext(child, filepath.Join(runtimeDir, "bin", "codex"), args...)
	cmd.Dir, cmd.Env = cwd, m.env(home, runtimeDir)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return errCodexPipe
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdin.Close()
		return errCodexPipe
	}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		stdin.Close()
		stdout.Close()
		return err
	}
	if cmd.Start() != nil {
		return errors.New("无法启动 Codex，请检查运行时和工作目录")
	}
	defer func() {
		stdin.Close() // EOF lets the server flush the thread before it exits.
		if err != nil {
			stop()
		}
		timer := time.AfterFunc(time.Second, stop)
		_ = cmd.Wait()
		timer.Stop()
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) // remaining helpers
	}()

	p := &codexPipe{ctx: ctx, in: json.NewEncoder(stdin), out: bufio.NewScanner(stdout)}
	p.out.Buffer(make([]byte, 64<<10), 16<<20)
	init := codexObject{"clientInfo": codexObject{"name": "fnos_codex_console", "version": version}, "capabilities": codexObject{"explicitGatewayOauth": true}}
	if err := p.call(1, "initialize", init, nil); err != nil {
		return err
	}
	if p.in.Encode(codexObject{"method": "initialized"}) != nil {
		return errCodexPipe
	}

	mode := "read-only"
	policy := codexObject{"type": "readOnly", "networkAccess": false}
	params := codexObject{"cwd": cwd, "approvalPolicy": "on-request", "approvalsReviewer": "user"}
	if writable {
		mode = "workspace-write"
		policy = codexObject{"type": "workspaceWrite", "networkAccess": false, "writableRoots": []string{}, "excludeSlashTmp": true, "excludeTmpdirEnvVar": true}
		params["config"] = codexObject{"sandbox_workspace_write": codexObject{"network_access": false, "writable_roots": []string{}, "exclude_slash_tmp": true, "exclude_tmpdir_env_var": true}}
	}
	params["sandbox"] = mode
	if m.profile.ID != "" {
		params["model"] = m.profile.Model
		params["modelProvider"] = providerID
	}
	method := "thread/start"
	if threadID != "" {
		method = "thread/resume"
		params["threadId"], params["excludeTurns"] = threadID, true
	}
	var opened struct {
		Thread                                                       struct{ ID string }
		Cwd, ApprovalPolicy, ApprovalsReviewer, Model, ModelProvider string
		Sandbox                                                      struct {
			Type          string
			NetworkAccess bool
			WritableRoots []string
		}
	}
	if err := p.call(2, method, params, &opened); err != nil {
		return err
	}
	if m.profile.ID != "" && (opened.Model != m.profile.Model || opened.ModelProvider != providerID) {
		return errors.New("Codex 未启用所选模型，已停止，请检查模型 ID 和兼容性")
	}
	id := opened.Thread.ID
	if !codexThreadID.MatchString(id) || (threadID != "" && id != threadID) {
		return errors.New("Codex 对话标识无效，请新建对话")
	}
	if filepath.Clean(opened.Cwd) != filepath.Clean(cwd) || opened.ApprovalPolicy != "on-request" || opened.ApprovalsReviewer != "user" ||
		opened.Sandbox.Type != policy["type"] || opened.Sandbox.NetworkAccess || len(opened.Sandbox.WritableRoots) != 0 {
		return errors.New("Codex 工作目录或沙箱策略不符，已停止对话")
	}
	emit("thread", id)
	var started struct{ Turn codexTurn }
	params = codexObject{
		"threadId": id, "cwd": cwd, "approvalPolicy": "on-request", "approvalsReviewer": "user", "sandboxPolicy": policy,
		"input": []codexObject{{"type": "text", "text": prompt}},
	}
	if m.profile.ID != "" {
		params["model"] = m.profile.Model
		if m.profile.Effort != "" {
			params["effort"] = m.profile.Effort
		}
	}
	if err := p.call(3, "turn/start", params, &started); err != nil {
		return err
	}
	return p.stream(id, started.Turn, emit)
}

func (p *codexPipe) call(id int, method string, params codexObject, dst any) error {
	if p.ctx.Err() != nil || p.in.Encode(codexObject{"id": id, "method": method, "params": params}) != nil {
		return errCodexPipe
	}
	earlyBytes := 0
	for {
		msg, err := p.read()
		if err != nil {
			return err
		}
		if msg.Method != "" {
			// Notifications may precede the turn/start response. Verify the turn ID before publishing.
			if method == "turn/start" {
				earlyBytes += len(msg.Params) + len(msg.Method) + 128
				if earlyBytes > 16<<20 {
					return errCodexPipe
				}
				p.early = append(p.early, msg)
			}
			continue
		}
		if string(msg.ID) != strconv.Itoa(id) {
			continue
		}
		if len(msg.Error) != 0 && string(msg.Error) != "null" {
			return codexFailure(msg.Error, method == "thread/resume")
		}
		if len(msg.Result) == 0 || (dst != nil && json.Unmarshal(msg.Result, dst) != nil) {
			return errCodexPipe
		}
		return nil
	}
}

func (p *codexPipe) read() (codexPacket, error) {
	for p.ctx.Err() == nil && p.out.Scan() {
		var msg codexPacket
		if json.Unmarshal(p.out.Bytes(), &msg) != nil {
			break
		}
		if msg.Method == "" || len(msg.ID) == 0 {
			return msg, nil
		}
		// Server request IDs are independent of client IDs. Never dispatch to the browser.
		var result codexObject
		switch msg.Method {
		case "item/commandExecution/requestApproval", "item/fileChange/requestApproval":
			result = codexObject{"decision": "decline"}
		case "item/permissions/requestApproval":
			result = codexObject{"permissions": codexObject{}, "scope": "turn"}
		case "item/tool/requestUserInput":
			result = codexObject{"answers": codexObject{}}
		case "mcpServer/elicitation/request":
			result = codexObject{"action": "decline"}
		case "item/tool/call":
			result = codexObject{"success": false, "errorMessage": "Unsupported tool"}
		case "execCommandApproval", "applyPatchApproval":
			result = codexObject{"decision": "abort"}
		}
		reply := codexObject{"id": msg.ID}
		if result == nil {
			reply["error"] = codexObject{"code": -32601, "message": "Unsupported request"}
		} else {
			reply["result"] = result
		}
		if p.in.Encode(reply) != nil {
			break
		}
	}
	return codexPacket{}, errCodexPipe
}

type codexItem struct{ ID, Type, Text string }
type codexTurn struct {
	ID, Status string
	Items      []codexItem
	Error      json.RawMessage
}

func (p *codexPipe) stream(thread string, turn codexTurn, emit func(string, string)) error {
	if turn.ID == "" {
		return errCodexPipe
	}
	seen := make(map[string]bool)
	complete := func(item codexItem) {
		if item.Type == "agentMessage" && item.Text != "" && !seen[item.ID] {
			seen[item.ID] = true
			emit("delta", item.Text)
		}
	}
	for turn.Status == "inProgress" {
		if p.ctx.Err() != nil {
			return errCodexPipe
		}
		var msg codexPacket
		if len(p.early) != 0 {
			msg, p.early = p.early[0], p.early[1:]
		} else {
			var err error
			if msg, err = p.read(); err != nil {
				return err
			}
		}
		switch msg.Method {
		case "item/agentMessage/delta", "item/completed", "turn/completed", "error", "item/started":
		default:
			continue
		}
		var ev struct {
			ThreadID, TurnID, ItemID, Delta string
			Item                            codexItem
			Turn                            codexTurn
			WillRetry                       bool
			Error                           json.RawMessage
		}
		if json.Unmarshal(msg.Params, &ev) != nil || ev.ThreadID != thread {
			continue
		}
		if msg.Method == "turn/completed" {
			if ev.Turn.ID == turn.ID {
				turn = ev.Turn
			}
			continue
		}
		if ev.TurnID != turn.ID {
			continue
		}
		switch msg.Method {
		case "item/agentMessage/delta":
			if ev.Delta != "" {
				seen[ev.ItemID] = true
				emit("delta", ev.Delta)
			}
		case "item/completed":
			complete(ev.Item)
		case "item/started":
			switch ev.Item.Type {
			case "commandExecution", "fileChange", "mcpToolCall", "webSearch":
				emit("status", "正在使用工具")
			}
		case "error":
			if !ev.WillRetry {
				return codexFailure(ev.Error, false)
			}
		}
	}
	switch turn.Status {
	case "completed":
		for _, item := range turn.Items {
			complete(item)
		}
		if len(seen) == 0 {
			return errors.New("本轮未收到文字回复，请重试")
		}
		return nil
	case "interrupted":
		return errors.New("Codex 对话已中断，请重试")
	default:
		return codexFailure(turn.Error, false)
	}
}

// RPC messages can include user data or credentials. Only return fixed local labels.
func codexFailure(raw json.RawMessage, resuming bool) error {
	text := strings.ToLower(string(raw))
	has := func(words ...string) bool {
		for _, word := range words {
			if strings.Contains(text, word) {
				return true
			}
		}
		return false
	}
	switch {
	case has("401", "403", "unauthorized", "authentication", "credentials", "not logged", "login", "sign in", "api key", "api_key", "access token"):
		return errors.New("模型服务认证失败或无权限。第三方模型请检查 API Key 和模型权限；默认服务请重新登录")
	case has("contextwindowexceeded", "context window"):
		return errors.New("对话内容过长，请新建对话")
	case has("429", "limitexceeded", "usage limit", "rate limit", "rate_limit", "quota", "budgetexceeded"):
		return errors.New("Codex 额度已用尽或请求过于频繁，请稍后重试")
	case has("connection", "network", "streamdisconnect", "timeout", "timed out", "sending request", "failedattempts", "serveroverloaded", "dns"):
		return errors.New("无法连接 Codex 服务，请检查网络后重试")
	case has("sandbox", "toomanydenials"):
		return errors.New("Codex 沙箱或权限限制阻止了本次操作")
	case resuming:
		return errors.New("无法恢复 Codex 对话，请新建对话")
	default:
		return errors.New("Codex 请求失败，请检查登录和模型配置后重试")
	}
}
