// Package network — WebSocket hub and per-client connection handlers.
//
// Each connection runs two goroutines:
//   readPump:  reads incoming binary messages, parses, dispatches to room
//   writePump: drains an outbound channel and writes to the socket
//
// This is the canonical Gorilla-style pattern but using coder/websocket which
// is the actively maintained successor to nhooyr.io/websocket.
package network

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/yourusername/arena-shooter/internal/protocol"
	"github.com/yourusername/arena-shooter/internal/room"
)

const (
	writeBufferSize = 256
	writeTimeout    = 5 * time.Second
	readTimeout     = 30 * time.Second
)

// Conn implements room.Client.
type Conn struct {
	id      uint32
	name    string
	ws      *websocket.Conn
	room    *room.Room
	out     chan []byte
	closed  atomic.Bool
	logger  *slog.Logger
}

func (c *Conn) ID() uint32   { return c.id }
func (c *Conn) Name() string { return c.name }

func (c *Conn) Send(data []byte) {
	if c.closed.Load() {
		return
	}
	select {
	case c.out <- data:
	default:
		// Outbound buffer full — slow client. Disconnect.
		c.logger.Warn("client outbound buffer full, dropping connection", "id", c.id)
		c.Close()
	}
}

func (c *Conn) Close() {
	if c.closed.CompareAndSwap(false, true) {
		_ = c.ws.Close(websocket.StatusNormalClosure, "")
	}
}

// Hub manages incoming connections and assigns them to rooms.
type Hub struct {
	defaultRoom *room.Room
	logger      *slog.Logger
	nextConnID  atomic.Uint32
}

func NewHub(r *room.Room, logger *slog.Logger) *Hub {
	return &Hub{defaultRoom: r, logger: logger}
}

// Handle is the http.Handler for /ws
func (h *Hub) Handle(w http.ResponseWriter, r *http.Request) {
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		// Disable origin check for the demo. In prod, restrict to known origins.
		InsecureSkipVerify: true,
		CompressionMode:    websocket.CompressionDisabled, // we use binary, already compact
	})
	if err != nil {
		h.logger.Warn("websocket accept failed", "err", err)
		return
	}

	connID := h.nextConnID.Add(1)
	conn := &Conn{
		id:     connID,
		ws:     ws,
		room:   h.defaultRoom,
		out:    make(chan []byte, writeBufferSize),
		logger: h.logger.With("conn", connID),
	}

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Wait for the join message before adding to the room
	if err := conn.handleJoin(ctx); err != nil {
		conn.logger.Info("join failed", "err", err)
		conn.Close()
		return
	}

	h.defaultRoom.Join(conn)
	defer h.defaultRoom.Leave(conn)

	go conn.writePump(ctx)
	conn.readPump(ctx)
}

func (c *Conn) handleJoin(ctx context.Context) error {
	readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	_, data, err := c.ws.Read(readCtx)
	if err != nil {
		return err
	}
	if len(data) < 2 || data[0] != protocol.MsgJoin {
		return errors.New("expected join message")
	}
	join, err := protocol.ParseJoin(data)
	if err != nil {
		return err
	}
	c.name = join.Name
	if c.name == "" {
		c.name = "Anon"
	}
	c.logger = c.logger.With("name", c.name)
	return nil
}

func (c *Conn) readPump(ctx context.Context) {
	defer c.Close()

	for {
		readCtx, cancel := context.WithTimeout(ctx, readTimeout)
		_, data, err := c.ws.Read(readCtx)
		cancel()
		if err != nil {
			return
		}
		if len(data) == 0 {
			continue
		}
		c.handleMessage(data)
	}
}

func (c *Conn) handleMessage(data []byte) {
	switch data[0] {
	case protocol.MsgInput:
		input, err := protocol.ParseInput(data)
		if err != nil {
			return
		}
		c.room.SubmitInput(room.InputEnvelope{
			PlayerID: c.id,
			Input:    input,
			Received: time.Now(),
		})

	case protocol.MsgPing:
		ping, err := protocol.ParsePing(data)
		if err != nil {
			return
		}
		pong := &protocol.PongMessage{
			ClientTime: ping.ClientTime,
			ServerTime: uint64(time.Now().UnixMilli()),
		}
		c.Send(pong.Marshal())

	case protocol.MsgLeave:
		c.Close()
	}
}

func (c *Conn) writePump(ctx context.Context) {
	defer c.Close()
	for {
		select {
		case <-ctx.Done():
			return
		case data, ok := <-c.out:
			if !ok {
				return
			}
			writeCtx, cancel := context.WithTimeout(ctx, writeTimeout)
			err := c.ws.Write(writeCtx, websocket.MessageBinary, data)
			cancel()
			if err != nil {
				return
			}
		}
	}
}
