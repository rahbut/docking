package terminal

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sync"

	"github.com/gorilla/websocket"
)

// WSControlMessage is the JSON envelope accepted from xterm.js clients.
type WSControlMessage struct {
	Type string `json:"type"` // "input" | "resize"
	Data string `json:"data,omitempty"`
	Cols uint   `json:"cols,omitempty"`
	Rows uint   `json:"rows,omitempty"`
}

// PTYSession abstracts an interactive PTY stream (e.g. Docker container exec).
type PTYSession struct {
	Reader io.Reader
	Writer io.Writer
	Resize func(ctx context.Context, rows, cols uint) error
	Close  func() error
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  4096,
	WriteBufferSize: 4096,
	CheckOrigin: func(r *http.Request) bool {
		// Same-origin or configured reverse proxy; authenticated before upgrade.
		return true
	},
}

// BridgeWebSocket upgrades r/w to a WebSocket and bridges bidirectional PTY
// I/O + resize events until either side closes.
func BridgeWebSocket(w http.ResponseWriter, r *http.Request, pty *PTYSession) error {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return err
	}
	defer conn.Close()
	if pty.Close != nil {
		defer pty.Close()
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	var writeMu sync.Mutex
	sendBytes := func(data []byte) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.WriteMessage(websocket.BinaryMessage, data)
	}

	// PTY -> WebSocket
	done := make(chan struct{})
	go func() {
		defer close(done)
		buf := make([]byte, 4096)
		for {
			n, rerr := pty.Reader.Read(buf)
			if n > 0 {
				if werr := sendBytes(buf[:n]); werr != nil {
					cancel()
					return
				}
			}
			if rerr != nil {
				cancel()
				return
			}
		}
	}()

	// WebSocket -> PTY
	go func() {
		for {
			msgType, payload, rerr := conn.ReadMessage()
			if rerr != nil {
				cancel()
				return
			}
			if msgType == websocket.BinaryMessage {
				if _, werr := pty.Writer.Write(payload); werr != nil {
					cancel()
					return
				}
				continue
			}

			var ctrl WSControlMessage
			if json.Unmarshal(payload, &ctrl) == nil && ctrl.Type != "" {
				switch ctrl.Type {
				case "resize":
					if pty.Resize != nil && ctrl.Rows > 0 && ctrl.Cols > 0 {
						_ = pty.Resize(ctx, ctrl.Rows, ctrl.Cols)
					}
				case "input":
					if _, werr := pty.Writer.Write([]byte(ctrl.Data)); werr != nil {
						cancel()
						return
					}
				}
				continue
			}

			// Fallback: raw text keystrokes
			if _, werr := pty.Writer.Write(payload); werr != nil {
				cancel()
				return
			}
		}
	}()

	select {
	case <-ctx.Done():
	case <-done:
	}
	return nil
}
