// Package game implements the pure snake game rules (D3/D4).
// It imports only the standard library (image, math/rand) and never
// touches a TTY or bubbletea, so it is unit-testable on its own.
package game

import (
	"image"
	"math/rand"
)

// Dir is the piper's heading direction.
type Dir int

const (
	DirUp Dir = iota
	DirDown
	DirLeft
	DirRight // DirRight is the start heading
)

// Default board dimensions (D4) — half the available-height size, since
// the auto-sized board takes half the height available to it.
const (
	DefaultWidth  = 20
	DefaultHeight = 10
)

// The two glyphs a note can show: a single eighth note (U+266A) or a
// beamed pair of eighth notes (U+266B). Which one a note shows is chosen
// at spawn and carried until it is eaten.
const (
	runeSingleNote = '♪' // U+266A single eighth note
	runeBeamedNote = '♫' // U+266B beamed eighth notes
)

// Note is a collectible eighth note on the board: one single eighth note
// or one beamed pair of eighth notes, picked at spawn.
type Note struct {
	X, Y  int
	Glyph rune
}

// State is one snake-game session: piper body, notes, heading, score.
type State struct {
	Piper []image.Point // head at [0]; len==1 at start
	Notes []Note        // len 1 here
	// Eaten is the trail of notes behind the head: whichever one gets
	// eaten is appended in eat order, so the trail reads as the notes the
	// piper has eaten, in order.
	Eaten []rune
	Dir   Dir
	Score int
	Over  bool
	W, H  int
	Rand  *rand.Rand
}

// NewState returns a fresh state with one note and the piper centered,
// heading DirRight on a w x h board.
func NewState(w, h int, r *rand.Rand) *State {
	cx, cy := w/2, h/2
	s := &State{
		Piper: []image.Point{{X: cx, Y: cy}},
		Eaten: []rune{},
		Dir:   DirRight,
		W:     w,
		H:     h,
		Rand:  r,
	}
	s.Notes = []Note{s.spawnNote()}
	return s
}

// spawnNote returns a random unoccupied board cell. If the board is full
// it returns an out-of-bounds sentinel so callers can detect the absence.
func (s *State) spawnNote() Note {
	free := s.W*s.H - len(s.Piper)
	if free <= 0 {
		return Note{X: -1, Y: -1}
	}
	for attempts := 0; attempts < free*4+8; attempts++ {
		n := Note{X: s.Rand.Intn(s.W), Y: s.Rand.Intn(s.H)}
		if s.noteFree(n) {
			// Occasionally (randomly) switch between a single eighth note
			// and a beamed pair: which one this note shows is picked here,
			// at spawn.
			n.Glyph = runeSingleNote
			if s.Rand.Intn(2) == 1 {
				n.Glyph = runeBeamedNote
			}
			return n
		}
	}
	return Note{X: -1, Y: -1}
}

func (s *State) noteFree(n Note) bool {
	for _, p := range s.Piper {
		if p.X == n.X && p.Y == n.Y {
			return false
		}
	}
	return true
}

// SetDir sets the heading, ignoring 180-degree reversals (the piper
// can never turn back on itself).
func (s *State) SetDir(d Dir) {
	switch d {
	case DirUp:
		if s.Dir == DirDown {
			return // 180-degree reversal, ignore
		}
	case DirDown:
		if s.Dir == DirUp {
			return
		}
	case DirLeft:
		if s.Dir == DirRight {
			return
		}
	case DirRight:
		if s.Dir == DirLeft {
			return
		}
	}
	s.Dir = d
}

// Step advances the game by one tick: out-of-bounds head => Over, head
// onto own body => Over. Eating a note grows the piper by 1, increments
// Score, and respawns a new note. Whichever glyph the eaten note showed
// stays in the trail — appended to Eaten, the notes behind the head, in
// eat order. It reports whether a note was eaten.
func (s *State) Step() (ate bool) {
	if s.Over {
		return false
	}
	head := s.Piper[0]
	var d image.Point
	switch s.Dir {
	case DirUp:
		d = image.Point{X: 0, Y: -1}
	case DirDown:
		d = image.Point{X: 0, Y: 1}
	case DirLeft:
		d = image.Point{X: -1, Y: 0}
	case DirRight:
		d = image.Point{X: 1, Y: 0}
	}
	next := head.Add(d)

	// Out-of-bounds head => Over.
	if next.X < 0 || next.X >= s.W || next.Y < 0 || next.Y >= s.H {
		s.Over = true
		return false
	}

	eat := len(s.Notes) > 0 && s.Notes[0].X == next.X && s.Notes[0].Y == next.Y

	// Head onto own body => Over. The tail cell is excluded because it
	// vacates the cell this tick (unless the piper just grew, in which
	// case the tail stays put).
	limit := len(s.Piper) - 1
	if eat {
		limit = len(s.Piper)
	}
	for _, p := range s.Piper[:limit] {
		if p == next {
			s.Over = true
			return false
		}
	}

	eaten := rune(0)
	if eat {
		eaten = s.Notes[0].Glyph
	}
	s.Piper = append([]image.Point{next}, s.Piper[:limit]...)
	if eat {
		// Whichever one gets eaten stays in the trail: the eaten note's
		// glyph joins the notes behind the head, in eat order.
		s.Eaten = append(s.Eaten, eaten)
		s.Score++
		s.Notes[0] = s.spawnNote()
		return true
	}
	return false
}

// At reports whether p holds a piper cell; used by the view layer to
// render the board.
func (s *State) At(p image.Point) bool {
	for _, q := range s.Piper {
		if q == p {
			return true
		}
	}
	return false
}
