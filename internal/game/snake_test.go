package game

import (
	"image"
	"math/rand"
	"testing"
)

// newTestState builds a deterministic state on a small board with a
// seeded rand so note placement is reproducible.
func newTestState(w, h int, seed int64) *State {
	return NewState(w, h, rand.New(rand.NewSource(seed)))
}

// Straight move: head advances one cell in DirRight, no eat, no growth.
func TestStepStraightMove(t *testing.T) {
	s := newTestState(5, 5, 1)
	s.Piper = []image.Point{{X: 2, Y: 2}} // head at center
	s.Notes = []Note{{X: 0, Y: 0}}        // far away note
	s.Dir = DirRight

	if ate := s.Step(); ate {
		t.Fatalf("Step() = true, want false on a plain move")
	}
	if got := s.Piper[0]; got != (image.Point{X: 3, Y: 2}) {
		t.Fatalf("head = %v, want {3,2}", got)
	}
	if len(s.Piper) != 1 {
		t.Fatalf("piper len = %d, want 1 (no growth without a note)", len(s.Piper))
	}
	if s.Score != 0 {
		t.Fatalf("score = %d, want 0", s.Score)
	}
	if s.Over {
		t.Fatal("over = true, want false on a safe move")
	}
}

// Eat-grow: moving onto a note grows the piper by 1, scores, respawns note.
func TestStepEatGrow(t *testing.T) {
	s := newTestState(5, 5, 1)
	s.Piper = []image.Point{{X: 2, Y: 2}}
	s.Notes = []Note{{X: 3, Y: 2}} // note directly ahead
	s.Dir = DirRight

	if ate := s.Step(); !ate {
		t.Fatal("Step() = false, want true after eating a note")
	}
	if len(s.Piper) != 2 {
		t.Fatalf("piper len = %d, want 2 (grow by one)", len(s.Piper))
	}
	if s.Piper[0] != (image.Point{X: 3, Y: 2}) || s.Piper[1] != (image.Point{X: 2, Y: 2}) {
		t.Fatalf("piper = %v, want head {3,2} over body {2,2}", s.Piper)
	}
	if s.Score != 1 {
		t.Fatalf("score = %d, want 1", s.Score)
	}
	if len(s.Notes) != 1 {
		t.Fatalf("notes len = %d, want 1 (respawned)", len(s.Notes))
	}
	if n := s.Notes[0]; s.At(image.Point{X: n.X, Y: n.Y}) {
		t.Fatalf("respawned note %v placed on top of the piper", n)
	}
}

// Wall-death: an out-of-bounds head ends the game without eating.
func TestStepWallDeath(t *testing.T) {
	s := newTestState(5, 5, 1)
	s.Piper = []image.Point{{X: 4, Y: 2}} // head on right wall
	s.Notes = []Note{{X: 0, Y: 0}}
	s.Dir = DirRight

	if ate := s.Step(); ate {
		t.Fatal("Step() = true, want false when dying at the wall")
	}
	if !s.Over {
		t.Fatal("over = false, want true after an out-of-bounds head")
	}
	if s.Score != 0 {
		t.Fatalf("score = %d, want 0 (no score on death)", s.Score)
	}
	if ate := s.Step(); ate || s.Over != true {
		t.Fatal("Step() after game over must stay inert")
	}
}

// Self-death: a head onto the piper's own body ends the game.
func TestStepSelfDeath(t *testing.T) {
	s := newTestState(5, 5, 1)
	// U-shaped body, head at (2,2) about to run into its own midsection.
	s.Piper = []image.Point{{X: 2, Y: 2}, {X: 2, Y: 3}, {X: 2, Y: 4}}
	s.Notes = []Note{{X: 0, Y: 0}}
	s.Dir = DirDown // heading straight into body cell (2,3)

	if ate := s.Step(); ate {
		t.Fatal("Step() = true, want false on self-collision")
	}
	if !s.Over {
		t.Fatal("over = false, want true after head onto own body")
	}
	if s.Score != 0 {
		t.Fatalf("score = %d, want 0 (no score on self-death)", s.Score)
	}
}

// No-reverse: SetDir ignores 180-degree reversals but allows 90-degree turns.
func TestSetDirNoReverse(t *testing.T) {
	s := newTestState(5, 5, 1) // starts heading DirRight

	s.SetDir(DirLeft) // 180° from DirRight
	if s.Dir != DirRight {
		t.Fatalf("dir = %v after left reversal, want DirRight (ignored)", s.Dir)
	}

	s.SetDir(DirUp) // legal 90° turn
	if s.Dir != DirUp {
		t.Fatalf("dir = %v after 90° turn, want DirUp", s.Dir)
	}

	s.SetDir(DirDown) // 180° from DirUp
	if s.Dir != DirUp {
		t.Fatalf("dir = %v after down reversal, want DirUp (ignored)", s.Dir)
	}

	if s.At(image.Point{X: 2, Y: 2}) != true {
		t.Fatal("At(center) = false, want true (center holds the piper head)")
	}
	if s.At(image.Point{X: 0, Y: 0}) != false {
		t.Fatal("At(far corner) = true, want false (corner is empty)")
	}
}

// A note's glyph is picked at spawn between the single eighth note and
// the beamed pair; across many spawns both show up.
func TestSpawnNoteRandomizesGlyph(t *testing.T) {
	s := newTestState(50, 50, 7)
	single, beamed := 0, 0
	for i := 0; i < 200; i++ {
		switch n := s.spawnNote(); n.Glyph {
		case runeSingleNote:
			single++
		case runeBeamedNote:
			beamed++
		}
	}
	if single == 0 {
		t.Fatal("single eighth notes never spawned, want them in the mix")
	}
	if beamed == 0 {
		t.Fatal("beamed eighth notes never spawned, want them in the mix")
	}
}

// Whichever one gets eaten appears in the correct order of the notes
// behind the head: the eaten note's glyph stays in the trail, and the
// trail reads as the eaten notes in eat order.
func TestStepEatenNoteJoinsTrailBehindHead(t *testing.T) {
	s := newTestState(5, 5, 1)
	s.Piper = []image.Point{{X: 0, Y: 2}} // head at left edge, heading right
	s.Dir = DirRight

	first := s.Notes[0] // spawn's own glyph — whichever one it shows
	first.X, first.Y = 1, 2
	s.Notes = []Note{first}
	if ate := s.Step(); !ate {
		t.Fatal("Step() = false, want true after eating the first note")
	}
	// The trail behind the head reads as the eaten notes, in eat order:
	// the first note's glyph joined the trail and stays.
	if got, want := s.Eaten[0], first.Glyph; got != want {
		t.Fatalf("trail reads %q, want %q (first note's glyph, in eat order)", got, want)
	}

	second := s.Notes[0] // respawned note's own glyph, too
	second.X, second.Y = 2, 2
	s.Notes = []Note{second}
	if ate := s.Step(); !ate {
		t.Fatal("Step() = false, want true after eating the second note")
	}
	// Eat order: the trail reads oldest-eaten to newest — the second
	// note's glyph sits behind the first's in the notes behind the head.
	if got, want := s.Eaten[1], second.Glyph; got != want {
		t.Fatalf("trail reads %q, want %q (second note's glyph — eat order preserved)", got, want)
	}
}
