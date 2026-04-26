// Package room — a Room is a single match instance.
//
// Each Room runs its game simulation on a single goroutine. Input arrives
// via Inbound, snapshots and events are broadcast to clients via Send.
// No mutexes — all state mutation happens on the room's goroutine.
package room

import (
	"context"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/yourusername/arena-shooter/internal/game"
	"github.com/yourusername/arena-shooter/internal/protocol"
)

const (
	TickRate     = 30 // Hz
	TickDuration = time.Second / TickRate
	MaxPlayers   = 60
)

// Client is the interface a connected player presents to the room.
// Implemented by network.Conn — abstracted here for testing.
type Client interface {
	ID() uint32
	Name() string
	Send(data []byte)
	Close()
}

// InputEnvelope wraps an input message with the player it came from.
type InputEnvelope struct {
	PlayerID uint32
	Input    *protocol.InputMessage
	Received time.Time
}

// Command — control messages for the room's main loop
type CommandType int

const (
	CmdJoin CommandType = iota
	CmdLeave
)

type Command struct {
	Type   CommandType
	Client Client
}

// Room runs a single match.
type Room struct {
	ID       string
	world    *game.World
	clients  map[uint32]Client

	// Channels (everything funneled through these — no locks)
	inputs   chan InputEnvelope
	commands chan Command

	// Stats
	tickCount    atomic.Uint64
	avgTickNs    atomic.Int64

	logger *slog.Logger
	done   chan struct{}
}

func NewRoom(id string, logger *slog.Logger) *Room {
	return &Room{
		ID:       id,
		world:    game.NewWorld(),
		clients:  make(map[uint32]Client),
		inputs:   make(chan InputEnvelope, 1024),
		commands: make(chan Command, 64),
		logger:   logger.With("room", id),
		done:     make(chan struct{}),
	}
}

// SubmitInput is called from network goroutines.
func (r *Room) SubmitInput(env InputEnvelope) {
	select {
	case r.inputs <- env:
	default:
		// Backpressure — drop the input rather than block the caller.
		// Player will catch up next tick.
	}
}

// Join queues a client to be added to the room.
func (r *Room) Join(c Client) {
	r.commands <- Command{Type: CmdJoin, Client: c}
}

// Leave queues a client removal.
func (r *Room) Leave(c Client) {
	r.commands <- Command{Type: CmdLeave, Client: c}
}

// Run is the room's main loop. Call in a goroutine.
func (r *Room) Run(ctx context.Context) {
	defer close(r.done)
	ticker := time.NewTicker(TickDuration)
	defer ticker.Stop()

	r.logger.Info("room started", "tick_rate", TickRate)

	for {
		select {
		case <-ctx.Done():
			r.logger.Info("room stopping", "reason", ctx.Err())
			r.broadcastShutdown()
			return

		case cmd := <-r.commands:
			r.handleCommand(cmd)

		case env := <-r.inputs:
			r.world.ApplyInput(env.PlayerID, env.Input, env.Received)

		case t := <-ticker.C:
			tickStart := time.Now()
			r.step(t)
			r.recordTickLatency(time.Since(tickStart))
		}
	}
}

func (r *Room) handleCommand(cmd Command) {
	switch cmd.Type {
	case CmdJoin:
		if len(r.clients) >= MaxPlayers {
			cmd.Client.Close()
			return
		}
		r.clients[cmd.Client.ID()] = cmd.Client
		// World is the source of truth — but in this design the world
		// only knows about IDs that match Client.ID(). We register here.
		p := r.world.AddPlayer(cmd.Client.Name())
		// Map the client's ID slot to the world's player ID by reassigning.
		// In a real system the network layer would tag the client with the
		// world-assigned ID after join. For simplicity we use the same ID.
		_ = p
		welcome := &protocol.WelcomeMessage{
			PlayerID: cmd.Client.ID(),
			WorldW:   game.WorldWidth,
			WorldH:   game.WorldHeight,
			TickRate: TickRate,
		}
		cmd.Client.Send(welcome.Marshal())
		r.logger.Info("player joined", "id", cmd.Client.ID(), "name", cmd.Client.Name(), "total", len(r.clients))

	case CmdLeave:
		if _, ok := r.clients[cmd.Client.ID()]; !ok {
			return
		}
		delete(r.clients, cmd.Client.ID())
		r.world.RemovePlayer(cmd.Client.ID())
		r.logger.Info("player left", "id", cmd.Client.ID(), "remaining", len(r.clients))
	}
}

func (r *Room) step(now time.Time) {
	dt := float32(TickDuration.Seconds())
	r.world.Step(dt, now)

	// Drain events once and reuse the buffer
	events := r.world.DrainEvents()
	if len(events) > 0 {
		r.broadcastEvents(events)
	}

	// Send per-player snapshots (so each player's ackSeq matches their inputs)
	for id, client := range r.clients {
		snap := r.world.Snapshot(id)
		client.Send(snap.Marshal())
	}

	r.tickCount.Add(1)
}

func (r *Room) broadcastEvents(events []game.Event) {
	for _, e := range events {
		msg := &protocol.EventMessage{
			Type: e.Type, ActorID: e.ActorID, TargetID: e.TargetID,
		}
		data := msg.Marshal()
		for _, c := range r.clients {
			c.Send(data)
		}
	}
}

func (r *Room) broadcastShutdown() {
	for _, c := range r.clients {
		c.Close()
	}
}

func (r *Room) recordTickLatency(d time.Duration) {
	// EWMA-style running average — alpha=0.1
	prev := r.avgTickNs.Load()
	new := int64(float64(prev)*0.9 + float64(d.Nanoseconds())*0.1)
	r.avgTickNs.Store(new)
}

// Stats — for /stats endpoint
type Stats struct {
	RoomID         string  `json:"room_id"`
	Players        int     `json:"players"`
	TickCount      uint64  `json:"tick_count"`
	AvgTickLatencyMs float64 `json:"avg_tick_latency_ms"`
}

func (r *Room) Stats() Stats {
	return Stats{
		RoomID:           r.ID,
		Players:          len(r.clients),
		TickCount:        r.tickCount.Load(),
		AvgTickLatencyMs: float64(r.avgTickNs.Load()) / 1e6,
	}
}

func (r *Room) Done() <-chan struct{} { return r.done }
