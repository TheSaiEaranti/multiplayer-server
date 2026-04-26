// Package game contains the authoritative game simulation.
//
// The world is a fixed-size 2D arena. Players move, aim, and fire projectiles.
// Hits do damage. At 0 HP the player dies, drops their weapon, respawns after 3s.
//
// Simulation runs at TickRate Hz on a single goroutine per room. State is
// guarded by no mutexes — input is delivered via channels in network.go.
package game

import (
	"math"
	"math/rand"
	"time"

	"github.com/yourusername/arena-shooter/internal/protocol"
)

const (
	WorldWidth      float32 = 1600
	WorldHeight     float32 = 900
	PlayerRadius    float32 = 20
	PlayerSpeed     float32 = 240 // units/sec
	ProjectileSpeed float32 = 600
	ProjectileRange float32 = 800
	FireCooldown            = 250 * time.Millisecond
	RespawnDelay            = 3 * time.Second
	MaxHealth       uint8   = 100
	BulletDamage    uint8   = 25
)

type Vec2 struct {
	X, Y float32
}

func (v Vec2) Add(o Vec2) Vec2 { return Vec2{v.X + o.X, v.Y + o.Y} }
func (v Vec2) Scale(s float32) Vec2 { return Vec2{v.X * s, v.Y * s} }
func (v Vec2) Length() float32 { return float32(math.Sqrt(float64(v.X*v.X + v.Y*v.Y))) }
func (v Vec2) Normalized() Vec2 {
	l := v.Length()
	if l < 1e-6 {
		return Vec2{}
	}
	return Vec2{v.X / l, v.Y / l}
}

// Player — controlled by a client
type Player struct {
	ID         uint32
	Name       string
	Pos        Vec2
	Vel        Vec2
	Aim        float32 // radians
	Health     uint8
	Score      uint32
	Alive      bool
	RespawnAt  time.Time
	LastFireAt time.Time

	// Networking
	LastInputSeq uint32 // for client reconciliation
}

// Projectile — bullet in flight
type Projectile struct {
	ID       uint32
	OwnerID  uint32
	Pos      Vec2
	Vel      Vec2
	Spawned  time.Time
}

// Event — emitted by simulation, drained by network layer
type Event struct {
	Type     protocol.EventType
	ActorID  uint32
	TargetID uint32
}

// World — full game state for a single room
type World struct {
	Players     map[uint32]*Player
	Projectiles map[uint32]*Projectile
	Events      []Event

	tick           uint32
	nextEntityID   uint32
	rng            *rand.Rand
}

func NewWorld() *World {
	return &World{
		Players:      make(map[uint32]*Player),
		Projectiles:  make(map[uint32]*Projectile),
		nextEntityID: 1,
		rng:          rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (w *World) Tick() uint32 { return w.tick }

// AddPlayer registers a new player and returns their ID
func (w *World) AddPlayer(name string) *Player {
	id := w.nextEntityID
	w.nextEntityID++
	p := &Player{
		ID:     id,
		Name:   name,
		Pos:    w.randomSpawnPoint(),
		Health: MaxHealth,
		Alive:  true,
	}
	w.Players[id] = p
	w.Events = append(w.Events, Event{Type: protocol.EventSpawn, ActorID: id})
	return p
}

func (w *World) RemovePlayer(id uint32) {
	delete(w.Players, id)
	w.Events = append(w.Events, Event{Type: protocol.EventLeave, ActorID: id})
}

func (w *World) randomSpawnPoint() Vec2 {
	return Vec2{
		X: 100 + w.rng.Float32()*(WorldWidth-200),
		Y: 100 + w.rng.Float32()*(WorldHeight-200),
	}
}

// ApplyInput sets a player's intended movement and aim from client input.
// Called from the network goroutine via the room's input channel.
func (w *World) ApplyInput(playerID uint32, input *protocol.InputMessage, now time.Time) {
	p, ok := w.Players[playerID]
	if !ok || !p.Alive {
		return
	}
	p.LastInputSeq = input.Sequence

	// Movement direction from button bitmask
	var dir Vec2
	if input.Buttons&protocol.BtnUp != 0 {
		dir.Y -= 1
	}
	if input.Buttons&protocol.BtnDown != 0 {
		dir.Y += 1
	}
	if input.Buttons&protocol.BtnLeft != 0 {
		dir.X -= 1
	}
	if input.Buttons&protocol.BtnRight != 0 {
		dir.X += 1
	}
	p.Vel = dir.Normalized().Scale(PlayerSpeed)

	// Aim — compute angle from player to aim point
	dx := input.AimX - p.Pos.X
	dy := input.AimY - p.Pos.Y
	p.Aim = float32(math.Atan2(float64(dy), float64(dx)))

	// Fire
	if input.Buttons&protocol.BtnFire != 0 && now.Sub(p.LastFireAt) >= FireCooldown {
		w.fireProjectile(p, now)
		p.LastFireAt = now
	}
}

func (w *World) fireProjectile(p *Player, now time.Time) {
	id := w.nextEntityID
	w.nextEntityID++
	dir := Vec2{X: float32(math.Cos(float64(p.Aim))), Y: float32(math.Sin(float64(p.Aim)))}
	w.Projectiles[id] = &Projectile{
		ID:      id,
		OwnerID: p.ID,
		Pos:     p.Pos.Add(dir.Scale(PlayerRadius + 5)),
		Vel:     dir.Scale(ProjectileSpeed),
		Spawned: now,
	}
}

// Step advances the simulation by dt seconds. Called from the room goroutine.
func (w *World) Step(dt float32, now time.Time) {
	w.tick++
	w.stepPlayers(dt, now)
	w.stepProjectiles(dt, now)
}

func (w *World) stepPlayers(dt float32, now time.Time) {
	for _, p := range w.Players {
		if !p.Alive {
			if now.After(p.RespawnAt) {
				p.Pos = w.randomSpawnPoint()
				p.Health = MaxHealth
				p.Alive = true
				w.Events = append(w.Events, Event{Type: protocol.EventSpawn, ActorID: p.ID})
			}
			continue
		}
		// Integrate position
		p.Pos = p.Pos.Add(p.Vel.Scale(dt))

		// Clamp to world bounds
		if p.Pos.X < PlayerRadius {
			p.Pos.X = PlayerRadius
		}
		if p.Pos.X > WorldWidth-PlayerRadius {
			p.Pos.X = WorldWidth - PlayerRadius
		}
		if p.Pos.Y < PlayerRadius {
			p.Pos.Y = PlayerRadius
		}
		if p.Pos.Y > WorldHeight-PlayerRadius {
			p.Pos.Y = WorldHeight - PlayerRadius
		}
	}
}

func (w *World) stepProjectiles(dt float32, now time.Time) {
	for id, proj := range w.Projectiles {
		// Integrate
		proj.Pos = proj.Pos.Add(proj.Vel.Scale(dt))

		// Range / bounds check
		traveled := now.Sub(proj.Spawned).Seconds()
		if traveled*float64(ProjectileSpeed) > float64(ProjectileRange) ||
			proj.Pos.X < 0 || proj.Pos.X > WorldWidth ||
			proj.Pos.Y < 0 || proj.Pos.Y > WorldHeight {
			delete(w.Projectiles, id)
			continue
		}

		// Collision with players
		for _, p := range w.Players {
			if !p.Alive || p.ID == proj.OwnerID {
				continue
			}
			dx := p.Pos.X - proj.Pos.X
			dy := p.Pos.Y - proj.Pos.Y
			if dx*dx+dy*dy <= PlayerRadius*PlayerRadius {
				w.applyDamage(p, proj.OwnerID, BulletDamage, now)
				delete(w.Projectiles, id)
				break
			}
		}
	}
}

func (w *World) applyDamage(target *Player, attackerID uint32, dmg uint8, now time.Time) {
	if target.Health <= dmg {
		target.Health = 0
		target.Alive = false
		target.RespawnAt = now.Add(RespawnDelay)
		if attacker, ok := w.Players[attackerID]; ok {
			attacker.Score++
		}
		w.Events = append(w.Events, Event{
			Type: protocol.EventKill, ActorID: attackerID, TargetID: target.ID,
		})
	} else {
		target.Health -= dmg
		w.Events = append(w.Events, Event{
			Type: protocol.EventHit, ActorID: attackerID, TargetID: target.ID,
		})
	}
}

// Snapshot builds a SnapshotMessage from current world state.
func (w *World) Snapshot(forPlayerID uint32) *protocol.SnapshotMessage {
	entities := make([]protocol.EntityState, 0, len(w.Players)+len(w.Projectiles))

	for _, p := range w.Players {
		if !p.Alive {
			continue
		}
		entities = append(entities, protocol.EntityState{
			ID:     p.ID,
			Type:   1,
			X:      p.Pos.X,
			Y:      p.Pos.Y,
			VX:     p.Vel.X,
			VY:     p.Vel.Y,
			Angle:  p.Aim,
			Health: p.Health,
		})
	}
	for _, pr := range w.Projectiles {
		entities = append(entities, protocol.EntityState{
			ID:    pr.ID,
			Type:  2,
			X:     pr.Pos.X,
			Y:     pr.Pos.Y,
			VX:    pr.Vel.X,
			VY:    pr.Vel.Y,
			Angle: 0,
		})
	}

	var ackSeq uint32
	if p, ok := w.Players[forPlayerID]; ok {
		ackSeq = p.LastInputSeq
	}

	return &protocol.SnapshotMessage{
		Tick:     w.tick,
		AckSeq:   ackSeq,
		Entities: entities,
	}
}

// DrainEvents returns and clears the pending event list.
func (w *World) DrainEvents() []Event {
	if len(w.Events) == 0 {
		return nil
	}
	out := w.Events
	w.Events = w.Events[:0]
	return out
}
