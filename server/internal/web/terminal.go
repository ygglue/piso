package web

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"sync"

	"github.com/creack/pty"
	"github.com/gorilla/websocket"
)

var termUpgrader = websocket.Upgrader{
	CheckOrigin: func(r *http.Request) bool {
		origin := r.Header.Get("Origin")
		if origin == "" {
			return true
		}
		u, err := url.Parse(origin)
		if err != nil {
			return false
		}
		return u.Host == r.Host
	},
}

type termMsg struct {
	Type string `json:"type"` // input | resize
	Data string `json:"data,omitempty"`
	Cols uint16 `json:"cols,omitempty"`
	Rows uint16 `json:"rows,omitempty"`
}

func (s *Server) handleAdminTerminalWS(w http.ResponseWriter, r *http.Request) {
	conn, err := termUpgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer conn.Close()

	shell := "/bin/bash"
	args := []string{"-l"}
	if _, err := os.Stat(shell); err != nil {
		shell = "/bin/sh"
		args = nil
	}

	cmd := exec.Command(shell, args...)
	cmd.Env = append(os.Environ(), "TERM=xterm-256color")

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 28, Cols: 100})
	if err != nil {
		_ = conn.WriteMessage(websocket.TextMessage, []byte("\r\nFailed to start PTY shell: "+err.Error()+"\r\n"))
		return
	}

	var closeOnce sync.Once
	cleanup := func() {
		closeOnce.Do(func() {
			_ = ptmx.Close()
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = cmd.Wait()
		})
	}
	defer cleanup()

	var wsWriteMu sync.Mutex
	done := make(chan struct{})

	// PTY -> WebSocket
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 {
				wsWriteMu.Lock()
				werr := conn.WriteMessage(websocket.BinaryMessage, buf[:n])
				wsWriteMu.Unlock()
				if werr != nil {
					return
				}
			}
			if err != nil {
				return
			}
		}
	}()

	// WebSocket -> PTY
	go func() {
		for {
			msgType, payload, err := conn.ReadMessage()
			if err != nil {
				cleanup()
				return
			}
			if msgType == websocket.TextMessage {
				var m termMsg
				if json.Unmarshal(payload, &m) == nil {
					switch m.Type {
					case "input":
						if m.Data != "" {
							_, _ = ptmx.Write([]byte(m.Data))
						}
						continue
					case "resize":
						if m.Cols > 0 && m.Rows > 0 {
							_ = pty.Setsize(ptmx, &pty.Winsize{Rows: m.Rows, Cols: m.Cols})
						}
						continue
					}
				}
			}
			if len(payload) > 0 {
				_, _ = ptmx.Write(payload)
			}
		}
	}()

	<-done
}
