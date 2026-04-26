// Package protocol defines the binary wire format for client-server messages.
//
// Wire format: [1 byte msg type][N bytes payload]
// All multi-byte integers are little-endian.
//
// This is a hand-rolled binary protocol — ~80% smaller than equivalent JSON.
// In production we'd use Protobuf or Cap'n Proto, but for a portfolio project
// the explicit byte layout makes the engineering tradeoffs visible.
package protocol

import (
	"encoding/binary"
	"errors"
	"math"
)

// Message types
const (
	// Client → Server
	MsgJoin       byte = 0x01 // Player joins with name
	MsgInput      byte = 0x02 // Movement + aim + fire input
	MsgPing       byte = 0x03 // Latency probe
	MsgLeave      byte = 0x04 // Voluntary disconnect

	// Server → Client
	MsgWelcome    byte = 0x81 // Initial state after join (your player ID, world size)
	MsgSnapshot   byte = 0x82 // Periodic world state (entities, scores)
	MsgEvent      byte = 0x83 // Discrete event (kill, hit, spawn)
	MsgPong       byte = 0x84 // Ping reply
	MsgError      byte = 0x8F // Server error
)

// Input flags (bitmask in InputMessage.Buttons)
const (
	BtnUp    uint8 = 1 << 0
	BtnDown  uint8 = 1 << 1
	BtnLeft  uint8 = 1 << 2
	BtnRight uint8 = 1 << 3
	BtnFire  uint8 = 1 << 4
)

// JoinMessage — client → server: hello, here is my player name
type JoinMessage struct {
	Name string
}

func (m *JoinMessage) Marshal() []byte {
	nameBytes := []byte(m.Name)
	if len(nameBytes) > 32 {
		nameBytes = nameBytes[:32]
	}
	buf := make([]byte, 2+len(nameBytes))
	buf[0] = MsgJoin
	buf[1] = byte(len(nameBytes))
	copy(buf[2:], nameBytes)
	return buf
}

func ParseJoin(data []byte) (*JoinMessage, error) {
	if len(data) < 2 {
		return nil, errors.New("join: too short")
	}
	nameLen := int(data[1])
	if len(data) < 2+nameLen {
		return nil, errors.New("join: truncated name")
	}
	return &JoinMessage{Name: string(data[2 : 2+nameLen])}, nil
}

// InputMessage — client → server: movement + aim + fire each tick
// Layout: [1 type][4 seq][1 buttons][4 aimX:float32][4 aimY:float32]
type InputMessage struct {
	Sequence uint32  // monotonic — server echoes back for reconciliation
	Buttons  uint8
	AimX     float32
	AimY     float32
}

func (m *InputMessage) Marshal() []byte {
	buf := make([]byte, 14)
	buf[0] = MsgInput
	binary.LittleEndian.PutUint32(buf[1:5], m.Sequence)
	buf[5] = m.Buttons
	binary.LittleEndian.PutUint32(buf[6:10], math.Float32bits(m.AimX))
	binary.LittleEndian.PutUint32(buf[10:14], math.Float32bits(m.AimY))
	return buf
}

func ParseInput(data []byte) (*InputMessage, error) {
	if len(data) < 14 {
		return nil, errors.New("input: too short")
	}
	return &InputMessage{
		Sequence: binary.LittleEndian.Uint32(data[1:5]),
		Buttons:  data[5],
		AimX:     math.Float32frombits(binary.LittleEndian.Uint32(data[6:10])),
		AimY:     math.Float32frombits(binary.LittleEndian.Uint32(data[10:14])),
	}, nil
}

// PingMessage — client → server: latency probe with client timestamp
type PingMessage struct {
	ClientTime uint64
}

func (m *PingMessage) Marshal() []byte {
	buf := make([]byte, 9)
	buf[0] = MsgPing
	binary.LittleEndian.PutUint64(buf[1:9], m.ClientTime)
	return buf
}

func ParsePing(data []byte) (*PingMessage, error) {
	if len(data) < 9 {
		return nil, errors.New("ping: too short")
	}
	return &PingMessage{ClientTime: binary.LittleEndian.Uint64(data[1:9])}, nil
}

// PongMessage — server → client: echoes client time + adds server time
type PongMessage struct {
	ClientTime uint64
	ServerTime uint64
}

func (m *PongMessage) Marshal() []byte {
	buf := make([]byte, 17)
	buf[0] = MsgPong
	binary.LittleEndian.PutUint64(buf[1:9], m.ClientTime)
	binary.LittleEndian.PutUint64(buf[9:17], m.ServerTime)
	return buf
}

// WelcomeMessage — server → client: initial state on join
type WelcomeMessage struct {
	PlayerID  uint32
	WorldW    float32
	WorldH    float32
	TickRate  uint8
}

func (m *WelcomeMessage) Marshal() []byte {
	buf := make([]byte, 14)
	buf[0] = MsgWelcome
	binary.LittleEndian.PutUint32(buf[1:5], m.PlayerID)
	binary.LittleEndian.PutUint32(buf[5:9], math.Float32bits(m.WorldW))
	binary.LittleEndian.PutUint32(buf[9:13], math.Float32bits(m.WorldH))
	buf[13] = m.TickRate
	return buf
}

// EntityState — one entity in a snapshot
type EntityState struct {
	ID     uint32
	Type   uint8   // 1=player, 2=projectile, 3=pickup
	X      float32
	Y      float32
	VX     float32
	VY     float32
	Angle  float32
	Health uint8
}

const entityStateSize = 4 + 1 + 4 + 4 + 4 + 4 + 4 + 1 // 26 bytes per entity

// SnapshotMessage — server → client: world state at this tick
// Layout: [1 type][4 tick][4 ack_seq][2 entity_count][N * entityState]
type SnapshotMessage struct {
	Tick     uint32
	AckSeq   uint32 // most recent input the server has processed
	Entities []EntityState
}

func (m *SnapshotMessage) Marshal() []byte {
	buf := make([]byte, 11+entityStateSize*len(m.Entities))
	buf[0] = MsgSnapshot
	binary.LittleEndian.PutUint32(buf[1:5], m.Tick)
	binary.LittleEndian.PutUint32(buf[5:9], m.AckSeq)
	binary.LittleEndian.PutUint16(buf[9:11], uint16(len(m.Entities)))

	off := 11
	for _, e := range m.Entities {
		binary.LittleEndian.PutUint32(buf[off:off+4], e.ID)
		buf[off+4] = e.Type
		binary.LittleEndian.PutUint32(buf[off+5:off+9], math.Float32bits(e.X))
		binary.LittleEndian.PutUint32(buf[off+9:off+13], math.Float32bits(e.Y))
		binary.LittleEndian.PutUint32(buf[off+13:off+17], math.Float32bits(e.VX))
		binary.LittleEndian.PutUint32(buf[off+17:off+21], math.Float32bits(e.VY))
		binary.LittleEndian.PutUint32(buf[off+21:off+25], math.Float32bits(e.Angle))
		buf[off+25] = e.Health
		off += entityStateSize
	}
	return buf
}

func ParseSnapshot(data []byte) (*SnapshotMessage, error) {
	if len(data) < 11 {
		return nil, errors.New("snapshot: too short")
	}
	count := binary.LittleEndian.Uint16(data[9:11])
	if len(data) < 11+entityStateSize*int(count) {
		return nil, errors.New("snapshot: truncated entities")
	}
	m := &SnapshotMessage{
		Tick:     binary.LittleEndian.Uint32(data[1:5]),
		AckSeq:   binary.LittleEndian.Uint32(data[5:9]),
		Entities: make([]EntityState, count),
	}
	off := 11
	for i := uint16(0); i < count; i++ {
		e := &m.Entities[i]
		e.ID = binary.LittleEndian.Uint32(data[off : off+4])
		e.Type = data[off+4]
		e.X = math.Float32frombits(binary.LittleEndian.Uint32(data[off+5 : off+9]))
		e.Y = math.Float32frombits(binary.LittleEndian.Uint32(data[off+9 : off+13]))
		e.VX = math.Float32frombits(binary.LittleEndian.Uint32(data[off+13 : off+17]))
		e.VY = math.Float32frombits(binary.LittleEndian.Uint32(data[off+17 : off+21]))
		e.Angle = math.Float32frombits(binary.LittleEndian.Uint32(data[off+21 : off+25]))
		e.Health = data[off+25]
		off += entityStateSize
	}
	return m, nil
}

// EventMessage — server → client: discrete events (kill, spawn, hit)
type EventType uint8

const (
	EventKill   EventType = 1
	EventSpawn  EventType = 2
	EventHit    EventType = 3
	EventLeave  EventType = 4
)

type EventMessage struct {
	Type      EventType
	ActorID   uint32 // killer / spawner / shooter
	TargetID  uint32 // victim / hit target (0 if N/A)
}

func (m *EventMessage) Marshal() []byte {
	buf := make([]byte, 10)
	buf[0] = MsgEvent
	buf[1] = byte(m.Type)
	binary.LittleEndian.PutUint32(buf[2:6], m.ActorID)
	binary.LittleEndian.PutUint32(buf[6:10], m.TargetID)
	return buf
}
