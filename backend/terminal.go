package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"
)

type sessionInfo struct {
	ID        string `json:"id"`
	Mode      string `json:"mode"`
	Workspace string `json:"workspace"`
	Active    bool   `json:"active"`
	ExitCode  *int   `json:"exitCode,omitempty"`
}

type session struct {
	mu      sync.Mutex
	uid     string
	info    sessionInfo
	cmd     *exec.Cmd
	tty     *os.File
	done    chan struct{}
	backlog []byte
	peer    *terminalPeer
	stats   processStats
}
type terminalPeer struct {
	ws   *websocket.Conn
	send chan []byte
}

func (s *session) snapshot() sessionInfo { s.mu.Lock(); defer s.mu.Unlock(); return s.info }

func newSession(uid, mode, name, work, home, runtimeDir string, model modelLaunch, ended func(int)) (*session, error) {
	if mode != "codex" {
		model = modelLaunch{}
	}
	var key [16]byte
	if _, err := rand.Read(key[:]); err != nil {
		return nil, err
	}
	args := []string{"-c", `cli_auth_credentials_store="file"`}
	switch mode {
	case "codex":
		args = append(args, model.flags()...)
		args = append(args, "--sandbox", "workspace-write", "--ask-for-approval", "on-request", "--no-alt-screen")
	case "login":
		args = append(args, "login", "--device-auth")
	case "logout":
		args = append(args, "logout")
	default:
		return nil, errors.New("未知会话类型")
	}
	cmd := exec.Command(filepath.Join(runtimeDir, "bin", "codex"), args...)
	cmd.Dir = work
	// Do not inherit fnOS platform credentials or the host user's environment.
	cmd.Env = model.env(home, runtimeDir)
	f, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 24, Cols: 100})
	if err != nil {
		return nil, err
	}
	// The child has its own copy. A detached or finished session must not
	// retain a provider credential in the parent exec.Cmd or its replay state.
	cmd.Env = nil
	s := &session{uid: uid, info: sessionInfo{ID: hex.EncodeToString(key[:]), Mode: mode, Workspace: name, Active: true}, cmd: cmd, tty: f, done: make(chan struct{})}
	s.stats = monitorProcess(cmd.Process.Pid)
	drain := make(chan struct{})
	go func() {
		defer close(drain)
		buf := make([]byte, 16384)
		for {
			n, err := f.Read(buf)
			if n != 0 {
				s.output(buf[:n])
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		_ = cmd.Wait()
		select {
		case <-drain:
		case <-time.After(200 * time.Millisecond):
		}
		_ = f.Close()
		<-drain
		code := cmd.ProcessState.ExitCode()
		s.mu.Lock()
		s.info.Active = false
		s.info.ExitCode = &code
		if mode != "codex" {
			s.backlog = nil
		}
		if s.peer != nil {
			close(s.peer.send)
			s.peer = nil
		}
		close(s.done)
		s.mu.Unlock()
		ended(code)
	}()
	return s, nil
}

func (s *session) output(data []byte) {
	const capBacklog = 256 << 10
	s.mu.Lock()
	defer s.mu.Unlock()
	if overflow := len(s.backlog) + len(data) - capBacklog; overflow > 0 {
		s.backlog = append(s.backlog[:0], s.backlog[overflow:]...)
	}
	s.backlog = append(s.backlog, data...)
	if p := s.peer; p != nil {
		select {
		case p.send <- append([]byte(nil), data...):
		default:
			_ = p.ws.Close()
			s.peer = nil
			close(p.send)
		}
	}
}

func (s *session) stop() {
	select {
	case <-s.done:
		return
	default:
	}
	_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGTERM)
	select {
	case <-s.done:
	case <-time.After(2 * time.Second):
		_ = syscall.Kill(-s.cmd.Process.Pid, syscall.SIGKILL)
		_ = s.tty.Close()
		select {
		case <-s.done:
		case <-time.After(time.Second):
		}
	}
}

func (s *session) connect(w http.ResponseWriter, r *http.Request, guard *pageGuard) {
	site := pageSite(r)
	up := websocket.Upgrader{CheckOrigin: func(req *http.Request) bool { return pageMatches(req, site) }, HandshakeTimeout: 5 * time.Second, EnableCompression: false}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	// Authenticate the first frame before sending output, replaying history or
	// replacing an existing peer. The proof must never appear in a URL or log.
	ws.SetReadLimit(512)
	_ = ws.SetReadDeadline(time.Now().Add(8 * time.Second))
	var hello struct{ Type, CSRF string }
	kind, data, err := ws.ReadMessage()
	if err != nil || kind != websocket.TextMessage || json.Unmarshal(data, &hello) != nil || hello.Type != "authorize" || !guard.valid(s.uid, site, hello.CSRF, time.Now()) {
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1008, "Page verification required"), time.Now().Add(time.Second))
		return
	}
	_ = ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if err = ws.WriteMessage(websocket.TextMessage, []byte(`{"type":"ready"}`)); err != nil {
		return
	}
	ws.SetReadLimit(32768)
	_ = ws.SetReadDeadline(time.Now().Add(80 * time.Second))
	ws.SetPongHandler(func(string) error { return ws.SetReadDeadline(time.Now().Add(80 * time.Second)) })
	p := &terminalPeer{ws: ws, send: make(chan []byte, 64)}
	s.mu.Lock()
	if len(s.backlog) > 0 {
		p.send <- append([]byte(nil), s.backlog...)
	}
	if s.info.Active {
		if previous := s.peer; previous != nil {
			_ = previous.ws.Close()
			close(previous.send)
		}
		s.peer = p
	} else {
		close(p.send)
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.peer == p {
			s.peer = nil
			close(p.send)
		}
		s.mu.Unlock()
	}()
	go func() {
		defer ws.Close()
		ticker := time.NewTicker(25 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case data, ok := <-p.send:
				if !ok {
					_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(1000, "session closed"), time.Now().Add(time.Second))
					return
				}
				_ = ws.SetWriteDeadline(time.Now().Add(6 * time.Second))
				if ws.WriteMessage(websocket.BinaryMessage, data) != nil {
					return
				}
			case <-ticker.C:
				if ws.WriteControl(websocket.PingMessage, nil, time.Now().Add(3*time.Second)) != nil {
					return
				}
			}
		}
	}()
	for {
		messageType, raw, err := ws.ReadMessage()
		if err != nil {
			return
		}
		if messageType != websocket.TextMessage {
			return
		}
		var m struct {
			Type string
			Data string
			Cols int
			Rows int
		}
		if json.Unmarshal(raw, &m) != nil {
			return
		}
		s.mu.Lock()
		active := s.peer == p && s.info.Active
		s.mu.Unlock()
		if !active {
			return
		}
		switch m.Type {
		case "input":
			if len(m.Data) > 24000 {
				return
			}
			if _, err = fmt.Fprint(s.tty, m.Data); err != nil {
				return
			}
		case "resize":
			if m.Cols >= 2 && m.Cols <= 500 && m.Rows >= 2 && m.Rows <= 300 {
				_ = pty.Setsize(s.tty, &pty.Winsize{Cols: uint16(m.Cols), Rows: uint16(m.Rows)})
			}
		default:
			return
		}
	}
}
