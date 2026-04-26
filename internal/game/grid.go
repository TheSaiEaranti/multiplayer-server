// Package game — spatial partitioning grid.
//
// Uniform grid for O(1) collision queries. At our scale (60 players, 200
// projectiles) brute-force is fine — but the grid is here to demonstrate
// the standard pattern and lets us scale to thousands of entities.
package game

type SpatialGrid struct {
	cellSize float32
	cols     int
	rows     int
	cells    map[uint32][]uint32 // cell key → entity IDs
}

func NewSpatialGrid(worldW, worldH, cellSize float32) *SpatialGrid {
	cols := int(worldW/cellSize) + 1
	rows := int(worldH/cellSize) + 1
	return &SpatialGrid{
		cellSize: cellSize,
		cols:     cols,
		rows:     rows,
		cells:    make(map[uint32][]uint32, cols*rows),
	}
}

func (g *SpatialGrid) cellKey(col, row int) uint32 {
	return uint32(row)*uint32(g.cols) + uint32(col)
}

func (g *SpatialGrid) cellOf(x, y float32) (int, int) {
	c := int(x / g.cellSize)
	r := int(y / g.cellSize)
	if c < 0 {
		c = 0
	}
	if r < 0 {
		r = 0
	}
	if c >= g.cols {
		c = g.cols - 1
	}
	if r >= g.rows {
		r = g.rows - 1
	}
	return c, r
}

func (g *SpatialGrid) Insert(id uint32, x, y float32) {
	col, row := g.cellOf(x, y)
	key := g.cellKey(col, row)
	g.cells[key] = append(g.cells[key], id)
}

func (g *SpatialGrid) Clear() {
	for k := range g.cells {
		g.cells[k] = g.cells[k][:0]
	}
}

// Query returns IDs of entities in cells overlapping the given AABB.
// Caller must check actual radius/collision.
func (g *SpatialGrid) Query(x, y, radius float32) []uint32 {
	c0, r0 := g.cellOf(x-radius, y-radius)
	c1, r1 := g.cellOf(x+radius, y+radius)
	var out []uint32
	for r := r0; r <= r1; r++ {
		for c := c0; c <= c1; c++ {
			out = append(out, g.cells[g.cellKey(c, r)]...)
		}
	}
	return out
}
