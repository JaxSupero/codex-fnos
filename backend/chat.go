package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// The browser receives only opaque, per-user conversation handles. Codex's
// thread identifier, protocol payloads and child environment stay server-side.
var chatHandle = regexp.MustCompile(`^[0-9a-f]{32}$`)

const maxChats = 64
const maxTurnBytes = 256 << 10
const maxChatBytes = 1 << 20

type chatMessage struct {
	Role string `json:"role"`
	Text string `json:"text"`
}
type chatSummary struct {
	ProfileID  string `json:"profileId,omitempty"`
	ModelLabel string `json:"modelLabel,omitempty"`
	ID         string `json:"id"`
	Title      string `json:"title"`
	Workspace  string `json:"workspace"`
	Updated    int64  `json:"updated"`
	Running    bool   `json:"running"`
	Writable   bool   `json:"writable"`
	Rev        int64  `json:"rev"`
}
type chatView struct {
	chatSummary
	Messages []chatMessage `json:"messages"`
	Status   string        `json:"status"`
	Error    string        `json:"error"`
}
type chatRecord struct {
	chatView
	Thread string `json:"codexThread"`
}
type chatJob struct {
	rec    chatRecord
	cancel context.CancelFunc
}
type chatRunner func(context.Context, string, string, string, string, string, bool, func(string, string)) error
type chatStore struct {
	mu      sync.Mutex
	jobs    map[string]*chatJob
	run     chatRunner // optional test implementation
	closing bool
	wg      sync.WaitGroup
}

func (c *chatStore) stopAll() {
	c.mu.Lock()
	c.closing = true
	for _, v := range c.jobs {
		v.cancel()
	}
	c.mu.Unlock()
	done := make(chan struct{})
	go func() { c.wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
	}
}
func (c *chatStore) active(uid string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if j := c.jobs[uid]; j != nil {
		return j.rec.ID
	}
	return ""
}
func chatPath(dir, id string) string { return filepath.Join(dir, id+".json") }
func loadChat(dir, id string) (chatRecord, error) {
	var rec chatRecord
	if !chatHandle.MatchString(id) {
		return rec, errors.New("对话编号不合法")
	}
	if err := readPrivateJSON(chatPath(dir, id), 8<<20, &rec); err != nil || rec.ID != id || len(rec.Messages) == 0 {
		return chatRecord{}, errors.New("未找到这条对话或记录不可用")
	}
	if rec.Running {
		rec.Running = false
		rec.Status = ""
		rec.Error = "上一次回复因服务中断而停止。请确认工作区状态后再继续。"
		rec.Rev++
	}
	return rec, nil
}
func (c *chatStore) readLocked(dir, uid, id string) (chatRecord, error) {
	if j := c.jobs[uid]; j != nil && j.rec.ID == id {
		return j.rec, nil
	}
	return loadChat(dir, id)
}
func chatFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	ids := []string{}
	for _, f := range entries {
		if id, ok := strings.CutSuffix(f.Name(), ".json"); ok && chatHandle.MatchString(id) && f.Type().IsRegular() {
			ids = append(ids, id)
		}
	}
	return ids, nil
}
func (c *chatStore) list(w http.ResponseWriter, dir, uid string) {
	ids, err := chatFiles(dir)
	if err != nil {
		issue(w, 500, "无法读取对话列表")
		return
	}
	rows := []chatSummary{}
	for _, id := range ids {
		c.mu.Lock()
		j := c.jobs[uid]
		if j != nil && j.rec.ID == id {
			rows = append(rows, j.rec.chatSummary)
			c.mu.Unlock()
			continue
		}
		c.mu.Unlock()
		// The header is first in each record. Read only this prefix, not old replies.
		f, err := os.Open(chatPath(dir, id))
		if err != nil {
			continue
		}
		d := json.NewDecoder(io.LimitReader(f, 32<<10))
		tok, err := d.Token()
		if err != nil || tok != json.Delim('{') {
			f.Close()
			continue
		}
		var summary chatSummary
		header := map[string]any{"profileId": &summary.ProfileID, "modelLabel": &summary.ModelLabel, "id": &summary.ID, "workspace": &summary.Workspace, "updated": &summary.Updated, "title": &summary.Title, "writable": &summary.Writable, "rev": &summary.Rev}
		for err == nil && d.More() {
			k, e := d.Token()
			if e != nil {
				break
			}
			fieldName, ok := k.(string)
			if !ok {
				err = errors.New("对话记录格式无效")
				break
			}
			if fieldName == "messages" {
				break
			}
			var skip bool
			field := header[fieldName]
			if field == nil {
				field = &skip
			}
			err = d.Decode(field)
		}
		f.Close()
		if err == nil && summary.ID == id {
			rows = append(rows, summary)
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Updated > rows[j].Updated })
	reply(w, 200, map[string]any{"chats": rows})
}

func (a *console) chatAPI(w http.ResponseWriter, r *http.Request, uid, route, runtimeDir string) {
	home, root, err := a.userPaths(uid)
	dir := filepath.Join(filepath.Dir(home), "chats")
	if err != nil || privateDir(dir) != nil {
		issue(w, 500, "无法准备私有对话目录")
		return
	}
	c := &a.chats
	switch {
	case route == "/api/chats" && r.Method == "GET":
		c.list(w, dir, uid)
	case route == "/api/chat" && r.Method == "GET":
		id := r.URL.Query().Get("id")
		c.mu.Lock()
		rec, err := c.readLocked(dir, uid, id)
		if err == nil {
			rec.Messages = append([]chatMessage(nil), rec.Messages...)
		}
		c.mu.Unlock()
		if err != nil {
			issue(w, 404, err.Error())
			return
		}
		// While a turn is running only the last assistant message can change.
		// A finished turn, a new turn, or a reopened tab gets a full snapshot.
		rev, e1 := strconv.ParseInt(r.URL.Query().Get("rev"), 10, 64)
		count, e2 := strconv.Atoi(r.URL.Query().Get("count"))
		if rec.Running && e1 == nil && e2 == nil && count > 0 && count == len(rec.Messages) && rev > 0 && rev <= rec.Rev {
			if rev == rec.Rev {
				reply(w, 200, map[string]bool{"unchanged": true})
				return
			}
			reply(w, 200, struct {
				chatSummary
				Partial bool        `json:"partial"`
				Status  string      `json:"status"`
				Last    chatMessage `json:"last"`
			}{rec.chatSummary, true, rec.Status, rec.Messages[count-1]})
			return
		}
		reply(w, 200, rec.chatView)
	case (route == "/api/chat/stop" && r.Method == "POST") || (route == "/api/chat" && r.Method == "DELETE"):
		var req struct {
			ID string `json:"id"`
		}
		if !decode(w, r, &req) {
			return
		}
		if !chatHandle.MatchString(req.ID) {
			issue(w, 400, "无效的对话")
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		job := c.jobs[uid]
		if r.Method == "DELETE" {
			if job != nil && job.rec.ID == req.ID {
				issue(w, 409, "请先停止回复")
				return
			}
			if os.Remove(chatPath(dir, req.ID)) != nil {
				issue(w, 404, "未找到记录")
				return
			}
		} else {
			if job == nil || job.rec.ID != req.ID {
				issue(w, 409, "这次回复已结束")
				return
			}
			job.cancel()
		}
		reply(w, 200, map[string]bool{"ok": true})
	case route == "/api/chat" && r.Method == "POST":
		var in struct {
			ID, Workspace, Prompt, ProfileID string
			Writable                         bool
			Rev                              int64
		}
		if !decode(w, r, &in) {
			return
		}
		if strings.TrimSpace(in.Prompt) == "" || len(in.Prompt) > 32768 || strings.ContainsRune(in.Prompt, 0) {
			issue(w, 400, "请输入消息，单条不超过 32 KiB")
			return
		}
		if !runtimeInstalled(runtimeDir) {
			issue(w, 409, "请先安装官方 Codex")
			return
		}
		ctx, done := context.WithTimeout(r.Context(), 10*time.Second)
		defer done()
		a.activityMu.Lock()
		defer a.activityMu.Unlock()
		cwd, err := workspaceDir(ctx, uid, home, root, in.Workspace, in.Writable)
		if err != nil {
			issue(w, 403, err.Error())
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.closing || a.ctx.Err() != nil {
			issue(w, 503, "服务正在停止")
			return
		}
		if c.jobs[uid] != nil {
			issue(w, 409, "你已有一条正在回复的对话，请等待完成或先停止")
			return
		}
		var rec chatRecord
		if in.ID != "" {
			rec, err = loadChat(dir, in.ID)
			if err != nil {
				issue(w, 404, err.Error())
				return
			}
			if rec.Rev != in.Rev {
				issue(w, 409, "对话已在其他页面更新，请重新打开这条对话")
				return
			}
			if rec.ProfileID != in.ProfileID {
				issue(w, 409, "该对话使用了其他模型配置，请切回原配置或新建对话")
				return
			}
			if rec.Workspace != in.Workspace {
				issue(w, 409, "此对话绑定了其他目录，请新建对话")
				return
			}
			if rec.Thread == "" && rec.Error == "" {
				issue(w, 409, "无法恢复上下文，请新建对话")
				return
			}
			n := 0
			for _, m := range rec.Messages {
				n += len(m.Text)
			}
			if n+len(in.Prompt)+maxTurnBytes > maxChatBytes || len(rec.Messages) >= 200 {
				issue(w, 409, "对话过长，请新建对话")
				return
			}
		} else {
			ids, err := chatFiles(dir)
			if err != nil || len(ids) >= maxChats {
				issue(w, 409, "最多保存 64 条网页对话，请先移除旧记录")
				return
			}
			var b [16]byte
			if _, err = rand.Read(b[:]); err != nil {
				issue(w, 500, "无法创建对话")
				return
			}
			rec.ID = hex.EncodeToString(b[:])
			rec.Workspace = in.Workspace
			text := []rune(strings.Join(strings.Fields(in.Prompt), " "))
			if len(text) > 36 {
				text = append(text[:36], '…')
			}
			rec.Title = string(text)
		}
		model, launchHome, err := prepareModel(home, uid, in.ProfileID)
		if err != nil {
			issue(w, 409, err.Error())
			return
		}
		rec.ProfileID = model.profile.ID
		if rec.ProfileID != "" {
			rec.ModelLabel = model.profile.Model
		}
		rec.Writable = in.Writable
		rec.Running = true
		rec.Status = "正在连接 Codex"
		rec.Error = ""
		rec.Rev++
		rec.Updated = time.Now().UnixMilli()
		rec.Messages = append(rec.Messages, chatMessage{"user", in.Prompt}, chatMessage{"assistant", ""})
		if err = writePrivateJSON(chatPath(dir, rec.ID), rec); err != nil {
			issue(w, 500, "无法保存对话，请检查应用数据盘")
			return
		}
		if c.jobs == nil {
			c.jobs = make(map[string]*chatJob)
		}
		runCtx, cancel := context.WithTimeout(a.ctx, 20*time.Minute)
		j := &chatJob{rec: rec, cancel: cancel}
		c.jobs[uid] = j
		c.wg.Add(1)
		go c.execute(runCtx, j, uid, dir, launchHome, runtimeDir, cwd, in.Prompt, model)
		// Serialize while locked, before this job can change its response buffer.
		reply(w, 202, rec.chatView)
	default:
		issue(w, 404, "对话接口不存在")
	}
}

func (c *chatStore) execute(ctx context.Context, j *chatJob, uid, dir, home, runtimeDir, cwd, prompt string, model modelLaunch) {
	defer c.wg.Done()
	defer j.cancel()
	c.mu.Lock()
	runner := c.run
	id := j.rec.ID
	thread := j.rec.Thread
	writable := j.rec.Writable
	c.mu.Unlock()
	if runner == nil {
		runner = model.turn
	}
	var stoppedFor string
	emit := func(kind, value string) {
		if ctx.Err() != nil {
			return
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		rec := &j.rec
		switch kind {
		case "thread":
			if len(value) == 0 || len(value) > 128 || strings.ContainsAny(value, "\x00\r\n/\\") || (thread != "" && thread != value) {
				stoppedFor = "无法恢复原对话，请新建对话"
				j.cancel()
				return
			}
			rec.Thread = value
			// Commit the Codex id once, before streaming the assistant's response.
			if writePrivateJSON(chatPath(dir, id), rec) != nil {
				stoppedFor = "无法保存上下文，请检查存储空间"
				j.cancel()
				return
			}
		case "delta":
			m := &rec.Messages[len(rec.Messages)-1]
			if len(m.Text)+len(value) > maxTurnBytes {
				stoppedFor = "回复超过 256 KiB，已停止。请分段提问。"
				j.cancel()
				return
			}
			if utf8.ValidString(value) {
				m.Text += value
			}
			rec.Status = "正在回复"
		case "status":
			if len(value) <= 180 {
				rec.Status = value
			}
		default:
			return
		}
		rec.Rev++
	}
	err := runner(ctx, home, runtimeDir, cwd, thread, prompt, writable, emit)
	c.mu.Lock()
	defer c.mu.Unlock()
	rec := &j.rec
	rec.Running = false
	rec.Rev++
	rec.Status = ""
	rec.Updated = time.Now().UnixMilli()
	switch {
	case stoppedFor != "":
		rec.Error = stoppedFor
	case ctx.Err() == context.DeadlineExceeded:
		rec.Error = "本次回复超时，已停止"
	case ctx.Err() != nil:
		rec.Error = "已停止回复。已执行的操作不会撤销。"
	case err != nil:
		rec.Error = err.Error()
	case rec.Messages[len(rec.Messages)-1].Text == "":
		rec.Error = "Codex 未返回文本，请检查登录或稍后重试。"
	}
	if writePrivateJSON(chatPath(dir, id), rec) != nil {
		// Do not leak message contents or filesystem errors to server logs.
		rec.Error = "写入对话记录失败，请检查应用数据盘"
	}
	delete(c.jobs, uid)
}
