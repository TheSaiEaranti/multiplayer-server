package game

import (
	"testing"
	"time"

	"github.com/yourusername/arena-shooter/internal/protocol"
)

func TestWorld_AddRemovePlayer(t *testing.T) {
	w := NewWorld()
	p := w.AddPlayer("alice")
	if p.Name != "alice" {
		t.Fatalf("name not set")
	}
	if _, ok := w.Players[p.ID]; !ok {
		t.Fatalf("player not registered")
	}
	w.RemovePlayer(p.ID)
	if _, ok := w.Players[p.ID]; ok {
		t.Fatalf("player not removed")
	}
}

func TestWorld_PlayerMovesOnInput(t *testing.T) {
	w := NewWorld()
	p := w.AddPlayer("alice")
	startX := p.Pos.X
	now := time.Now()

	w.ApplyInput(p.ID, &protocol.InputMessage{
		Sequence: 1,
		Buttons:  protocol.BtnRight,
		AimX:     p.Pos.X + 100,
		AimY:     p.Pos.Y,
	}, now)

	w.Step(0.1, now.Add(100*time.Millisecond))

	if p.Pos.X <= startX {
		t.Fatalf("expected player to move right, got x=%f startX=%f", p.Pos.X, startX)
	}
}

func TestWorld_FireProjectileCreatesProjectile(t *testing.T) {
	w := NewWorld()
	p := w.AddPlayer("alice")
	now := time.Now()

	w.ApplyInput(p.ID, &protocol.InputMessage{
		Sequence: 1,
		Buttons:  protocol.BtnFire,
		AimX:     p.Pos.X + 100,
		AimY:     p.Pos.Y,
	}, now)

	if len(w.Projectiles) != 1 {
		t.Fatalf("expected 1 projectile, got %d", len(w.Projectiles))
	}
}

func TestWorld_FireCooldown(t *testing.T) {
	w := NewWorld()
	p := w.AddPlayer("alice")
	now := time.Now()

	for i := 0; i < 5; i++ {
		w.ApplyInput(p.ID, &protocol.InputMessage{
			Sequence: uint32(i),
			Buttons:  protocol.BtnFire,
			AimX:     p.Pos.X + 100,
			AimY:     p.Pos.Y,
		}, now)
	}

	if len(w.Projectiles) != 1 {
		t.Fatalf("cooldown failed: expected 1 projectile, got %d", len(w.Projectiles))
	}
}

func TestWorld_ProjectileHitsAndKills(t *testing.T) {
	w := NewWorld()
	shooter := w.AddPlayer("shooter")
	target := w.AddPlayer("target")
	target.Pos = Vec2{X: shooter.Pos.X + 50, Y: shooter.Pos.Y}
	target.Health = BulletDamage // one shot kill

	now := time.Now()
	w.ApplyInput(shooter.ID, &protocol.InputMessage{
		Sequence: 1,
		Buttons:  protocol.BtnFire,
		AimX:     target.Pos.X,
		AimY:     target.Pos.Y,
	}, now)

	// Step until projectile reaches target (well within range)
	for i := 0; i < 30; i++ {
		w.Step(1.0/30.0, now.Add(time.Duration(i)*time.Millisecond*33))
	}

	if target.Alive {
		t.Fatalf("target should be dead")
	}
	if shooter.Score != 1 {
		t.Fatalf("expected shooter score=1, got %d", shooter.Score)
	}
}

func TestWorld_PlayerStaysInBounds(t *testing.T) {
	w := NewWorld()
	p := w.AddPlayer("alice")
	p.Pos = Vec2{X: 50, Y: 50}
	now := time.Now()

	// Move left for several seconds
	for i := 0; i < 60; i++ {
		w.ApplyInput(p.ID, &protocol.InputMessage{
			Sequence: uint32(i),
			Buttons:  protocol.BtnLeft,
		}, now)
		w.Step(1.0/30.0, now.Add(time.Duration(i)*time.Millisecond*33))
	}

	if p.Pos.X < PlayerRadius {
		t.Fatalf("player escaped left bound: x=%f", p.Pos.X)
	}
}

func TestWorld_SnapshotMatchesState(t *testing.T) {
	w := NewWorld()
	p1 := w.AddPlayer("alice")
	p2 := w.AddPlayer("bob")
	_ = p2

	snap := w.Snapshot(p1.ID)
	if len(snap.Entities) != 2 {
		t.Fatalf("expected 2 entities in snapshot, got %d", len(snap.Entities))
	}
}

func TestProtocol_RoundtripInput(t *testing.T) {
	original := &protocol.InputMessage{
		Sequence: 42,
		Buttons:  protocol.BtnUp | protocol.BtnFire,
		AimX:     123.45,
		AimY:     -67.89,
	}
	parsed, err := protocol.ParseInput(original.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Sequence != original.Sequence ||
		parsed.Buttons != original.Buttons ||
		parsed.AimX != original.AimX ||
		parsed.AimY != original.AimY {
		t.Fatalf("roundtrip mismatch: %+v vs %+v", parsed, original)
	}
}

func TestProtocol_RoundtripSnapshot(t *testing.T) {
	original := &protocol.SnapshotMessage{
		Tick:   1000,
		AckSeq: 42,
		Entities: []protocol.EntityState{
			{ID: 1, Type: 1, X: 100, Y: 200, VX: 5, VY: -3, Angle: 1.57, Health: 80},
			{ID: 2, Type: 2, X: 300, Y: 400, VX: 600, VY: 0, Angle: 0, Health: 0},
		},
	}
	parsed, err := protocol.ParseSnapshot(original.Marshal())
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Tick != original.Tick || parsed.AckSeq != original.AckSeq {
		t.Fatalf("header mismatch")
	}
	if len(parsed.Entities) != len(original.Entities) {
		t.Fatalf("entity count mismatch")
	}
	for i, e := range parsed.Entities {
		o := original.Entities[i]
		if e.ID != o.ID || e.Type != o.Type || e.X != o.X || e.Y != o.Y || e.Health != o.Health {
			t.Fatalf("entity %d mismatch: %+v vs %+v", i, e, o)
		}
	}
}

func TestSpatialGrid_QueryReturnsLocalEntities(t *testing.T) {
	g := NewSpatialGrid(1600, 900, 100)
	g.Insert(1, 50, 50)
	g.Insert(2, 60, 60)
	g.Insert(3, 1500, 800)

	results := g.Query(55, 55, 30)
	found := map[uint32]bool{}
	for _, id := range results {
		found[id] = true
	}
	if !found[1] || !found[2] {
		t.Fatalf("expected ids 1,2 in query result, got %v", found)
	}
	if found[3] {
		t.Fatalf("did not expect id 3 in local query")
	}
}
