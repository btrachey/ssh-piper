package game

import (
	"image"
	"math/rand"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/btrachey/ssh-piper/internal/highscore"
)

// newTestStore builds a shared top-10 store backed by a file in a temp dir.
func newTestStore(t *testing.T) (path string, store *highscore.Store) {
	t.Helper()

	path = filepath.Join(t.TempDir(), "highscores.json")
	store, err := highscore.LoadStore(path, 10)
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}
	return path, store
}

// placeholderText stands in for the configured end-game text (D2) in tests:
// assertions care about the mechanism (text renders, text hides), never the
// content itself.
const placeholderText = "placeholder text"

// newTestModel builds a Model on a fresh board against an empty temp store,
// with a deterministic rand so note placement is reproducible.
func newTestModel(t *testing.T) (Model, string) {
	t.Helper()

	path, store := newTestStore(t)
	m := NewModel(Config{Text: placeholderText}, store,
		rand.New(rand.NewSource(1)))
	return m, path
}

// press drives Update with a named key, as the real key handler would, and
// returns the resulting command (nil when the model asks for no IO).
func press(t *testing.T, m *Model, key string) tea.Cmd {
	t.Helper()

	var k tea.KeyMsg
	switch key {
	case "q":
		k = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("q")}
	case "ctrl+c":
		k = tea.KeyMsg{Type: tea.KeyCtrlC}
	case "esc":
		k = tea.KeyMsg{Type: tea.KeyEsc}
	case "enter":
		k = tea.KeyMsg{Type: tea.KeyEnter}
	default:
		t.Fatalf("press: unknown key %q", key)
	}

	_, cmd := m.Update(k)
	return cmd
}

// tickOnce drives Update with a single game tick and returns its command.
func tickOnce(t *testing.T, m *Model) tea.Cmd {
	t.Helper()

	_, cmd := m.Update(tickMsg(time.Now()))
	return cmd
}

// typeName forwards each rune of s to the focused textinput, mirroring how
// Update forwards runes during name entry, and reports the cursor-blink
// command the input last scheduled.
func typeName(t *testing.T, m *Model, s string) tea.Cmd {
	t.Helper()

	var cmd tea.Cmd
	for _, r := range s {
		_, cmd = m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}})
	}
	return cmd
}

// TestModel_KeyQuits covers the mid-game two-stage quit: q/ctrl+c/esc first
// display the final screen (D2) — the connection survives it — and only a
// second press ends the session. Nothing auto-closes; the closing message
// always displays before a session ends.
func TestModel_KeyQuits(t *testing.T) {
	for _, key := range []string{"q", "ctrl+c", "esc"} {
		m, _ := newTestModel(t)

		// First press hands over to the final message instead of closing.
		if cmd := press(t, &m, key); cmd != nil {
			t.Fatalf("Update(%q) cmd = %v, want nil (final screen displays instead)", key, cmd)
		}
		if m.ph != phaseText {
			t.Fatalf("Update(%q) phase = %d, want phaseText (final screen before closing)", key, m.ph)
		}

		// Second press on the final screen ends the connection.
		if cmd := press(t, &m, key); cmd == nil {
			t.Fatalf("Update(%q) cmd = nil on the final screen, want tea.Quit", key)
		} else if got, want := cmd(), tea.Quit(); got != want {
			t.Fatalf("Update(%q) cmd = %T, want tea.QuitMsg", key, got)
		}
	}
}

// TestModel_TickStopsUnderFinalMessage covers the freeze: once the final
// message is up (phaseText) the game is frozen underneath it — a tick there
// neither steps the rules nor reschedules the next tick, so the game-over
// path can never flip the phase back under the player's fingers.
func TestModel_TickStopsUnderFinalMessage(t *testing.T) {
	m, _ := newTestModel(t)
	m.ph = phaseText
	headBefore := m.st.Piper[0]

	if _, cmd := m.Update(tickMsg{}); cmd != nil {
		t.Fatalf("Update(tick) under final message cmd = %v, want nil (tick chain dies with the board)", cmd)
	}
	if got, want := m.st.Piper[0], headBefore; got != want {
		t.Fatalf("head moved under final message: %v, want %v (game frozen beneath the message)", got, want)
	}
}

// TestModel_FinalViewRendersSocialLinks covers the page's anchors: the final
// view renders each social link text as a terminal hyperlink (OSC 8) — the
// terminal analogue of <a href>. Expected bytes derive from the socialLinks
// map itself; the test duplicates no content.
func TestModel_FinalViewRendersSocialLinks(t *testing.T) {
	dir := t.TempDir()
	store, err := highscore.LoadStore(dir+"/hs.json", 10)
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}

	parts := make([]string, 0, len(socialLinks))
	for _, l := range socialLinks {
		parts = append(parts, l.text)
	}
	text := strings.Join(parts, " | ") // page .social structure, not content

	m := NewModel(Config{Text: text}, store, rand.New(rand.NewSource(1)))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	m.ph = phaseText
	view := m.View()
	for _, l := range socialLinks {
		link := "\x1b]8;;" + l.href + "\x07" + l.text + "\x1b]8;;\x07"
		if !strings.Contains(view, link) {
			t.Errorf("final view missing hyperlink for %q", l.text)
		}
	}
}

// TestModel_TickMovesHead covers the play phase: one tick advances the head
// one cell and reschedules the next tick.
func TestModel_TickMovesHead(t *testing.T) {
	m, _ := newTestModel(t)

	before := m.st.Piper[0] // piper starts centered, heading DirRight
	cmd := tickOnce(t, &m)
	if cmd == nil {
		t.Fatal("Update(tick) cmd = nil, want the next tick")
	}
	if _, ok := cmd().(tickMsg); !ok {
		t.Fatalf("Update(tick) cmd = %T, want a tickMsg", cmd())
	}

	if got := m.st.Piper[0]; got != (image.Point{X: before.X + 1, Y: before.Y}) {
		t.Fatalf("head = %v after tick, want %v (one cell right)", got,
			image.Point{X: before.X + 1, Y: before.Y})
	}
	if got, want := m.st.Piper[0], (image.Point{X: m.st.W/2 + 1, Y: m.st.H / 2}); got != want {
		t.Fatalf("head = %v, want %v (starts centred, one step right)", got, want)
	}
	if m.st.Over {
		t.Fatal("over = true after a safe move, want false")
	}
}

// TestModel_Qualifies_EntersName covers D5 end to end: a qualifying score
// enters the name phase, the typed name plus score is written to the store,
// and enter quits.
func TestModel_Qualifies_EntersName(t *testing.T) {
	m, path := newTestModel(t)

	// The run just ended with a qualifying score; the store is empty, so
	// anything below the cap of 10 qualifies.
	m.st.Over = true
	m.st.Score = 7

	if cmd := tickOnce(t, &m); cmd == nil || cmd() == nil {
		t.Fatal("Update(tick) after game over = nil cmd, want m.name.Focus()")
	}
	if m.ph != phaseEnterName {
		t.Fatalf("phase = %d, want phaseEnterName", m.ph)
	}
	if !m.name.Focused() {
		t.Fatal("name input focused = false, want true in the name phase")
	}

	// Runes are forwarded to the textinput; the input schedules its cursor
	// blink, proving Update really hands the keystrokes to textinput.Update.
	if cmd := typeName(t, &m, "piper"); cmd == nil {
		t.Fatal("typed runes cmd = nil, want the focused input's blink command")
	} else if _, ok := cmd().(cursor.BlinkMsg); !ok {
		t.Fatalf("typed runes cmd = %T, want cursor.BlinkMsg", cmd())
	}
	if got := m.name.Value(); got != "piper" {
		t.Fatalf("name value = %q, want %q", got, "piper")
	}

	// Backspace and tab are forwarded too: backspace deletes the rune before
	// the cursor, tab reaches the completion/suggestion keymap unchanged.
	if _, cmd := m.Update(tea.KeyMsg{Type: tea.KeyBackspace}); cmd == nil {
		t.Fatal("backspace cmd = nil, want the focused input's blink command")
	} else if _, ok := cmd().(cursor.BlinkMsg); !ok {
		t.Fatalf("backspace cmd = %T, want cursor.BlinkMsg", cmd())
	}
	if got := m.name.Value(); got != "pipe" {
		t.Fatalf("name value after backspace = %q, want %q", got, "pipe")
	}

	// Tab belongs to the completion keymap (bubbles/textinput v1.0.0 binds it
	// to AcceptSuggestion), so Update hands it to m.name.Update and gets no
	// command back: it schedules neither a cursor blink nor a quit. Assert the
	// forwarding itself instead of a command that never arrives — the run must
	// still be in the name phase with the value untouched, and the model's
	// input must land exactly where a direct m.name.Update(tab) leaves it.
	tab := tea.KeyMsg{Type: tea.KeyTab}
	if _, cmd := m.Update(tab); cmd != nil {
		t.Fatalf("tab cmd = %v, want nil (tab forwards to the completion keymap and schedules no command)", cmd)
	}
	if got := m.name.Value(); got != "pipe" {
		t.Fatalf("name value after tab = %q, want %q (tab is not a rune)", got, "pipe")
	}
	if m.ph != phaseEnterName {
		t.Fatalf("phase = %d after tab, want phaseEnterName (tab does not commit or quit)", m.ph)
	}
	forwarded := m.name // value receiver copy: mirrors what Update forwards to m.name.Update
	fwd, _ := forwarded.Update(tab)
	if got, want := m.name.View(), fwd.View(); got != want {
		t.Fatalf("tab forwarded to m.name.Update: model input view = %q, directly forwarded input view = %q",
			got, want)
	}

	// Enter stores the name and shows the closing message (D2); nothing
	// auto-closes — the session waits for the player to quit (q/esc).
	if cmd := press(t, &m, "enter"); cmd != nil {
		t.Fatalf("Update(enter) cmd = %v, want nil (session waits for q/esc)", cmd)
	}
	if m.ph != phaseDone {
		t.Fatalf("phase = %d, want phaseDone after the name is committed", m.ph)
	}
	// On the post-game screen the keys are context-dependent: q first
	// replaces the whole stack with the final message alone (scoreboard and
	// game components gone), and only then does esc end the session.
	// (ctrl+c on the final message ends it too — pinned in
	// TestModel_NonQualifies_Quits.)
	if cmd := press(t, &m, "q"); cmd != nil {
		t.Fatalf("Update(q) cmd = %v, want nil (scoreboard replaced by final message)", cmd)
	}
	if m.ph != phaseText {
		t.Fatalf("phase = %d, want phaseText after dismissing the score screen", m.ph)
	}
	if cmd := press(t, &m, "esc"); cmd == nil {
		t.Fatal("Update(esc) cmd = nil on the final message, want tea.Quit")
	} else if got, want := cmd(), tea.Quit(); got != want {
		t.Fatalf("Update(esc) cmd = %T, want tea.QuitMsg", got)
	}

	// The entry went to the shared store...
	got := m.store.Top()
	if len(got) != 1 {
		t.Fatalf("store Top() len = %d, want 1", len(got))
	}
	if got[0].Name != "pipe" || got[0].Score != 7 {
		t.Fatalf("stored entry = %+v, want {Name:pipe Score:7}", got[0])
	}

	// ...and persisted, so it survives the session (reload from disk).
	reloaded, err := highscore.LoadStore(path, 10)
	if err != nil {
		t.Fatalf("LoadStore round-trip: %v", err)
	}
	want := reloaded.Top()
	if len(want) != 1 || want[0] != (highscore.Entry{Name: "pipe", Score: 7}) {
		t.Fatalf("persisted Top() = %+v, want one entry {pipe 7}", want)
	}
}

// TestModel_NameEntry_Quits covers quitting from the name-entry prompt (D5):
// esc and ctrl+c end the session without recording the score; the entry is
// abandoned, not committed.
func TestModel_NameEntry_Quits(t *testing.T) {
	for _, key := range []string{"esc", "ctrl+c"} {
		m, path := newTestModel(t)

		// Qualifying score on an empty store => name entry prompt.
		m.st.Over = true
		m.st.Score = 7
		if cmd := tickOnce(t, &m); cmd == nil || cmd() == nil {
			t.Fatalf("Update(tick) before %q = nil cmd, want focus cmd", key)
		}
		if m.ph != phaseEnterName {
			t.Fatalf("phase = %d before %q, want phaseEnterName", m.ph, key)
		}

		cmd := press(t, &m, key)
		if cmd == nil {
			t.Fatalf("Update(%q) cmd = nil, want tea.Quit", key)
		}
		if got, want := cmd(), tea.Quit(); got != want {
			t.Fatalf("Update(%q) cmd = %T, want tea.QuitMsg", key, got)
		}
		if m.ph != phaseEnterName {
			t.Fatalf("phase = %d after %q, want phaseEnterName (quit ends the program)", m.ph, key)
		}

		// Abandoned entry stores nothing — on disk or in memory.
		if got := m.store.Top(); len(got) != 0 {
			t.Fatalf("store Top() len = %d after %q, want 0 (abandoned entry records nothing)", len(got), key)
		}
		reloaded, err := highscore.LoadStore(path, 10)
		if err != nil {
			t.Fatalf("LoadStore round-trip after %q: %v", key, err)
		}
		if got := reloaded.Top(); len(got) != 0 {
			t.Fatalf("persisted Top() len = %d after %q, want 0", len(got), key)
		}
	}
}

// TestModel_WindowSizeResizesBoard covers the auto-sizing: the board fills
// the available terminal height — terminal height less the chrome View
// stacks with it — and stays square on screen (terminal cells are roughly
// twice as tall as wide, so cols = 2×rows); the whole stack still fits the
// terminal (nothing clips at the top) and is centred left/right within the
// reported terminal width.
func TestModel_WindowSizeResizesBoard(t *testing.T) {
	m, _ := newTestModel(t)

	const (
		termW = 80
		termH = 24
	)
	if _, cmd := m.Update(tea.WindowSizeMsg{Width: termW, Height: termH}); cmd != nil {
		t.Fatalf("Update(WindowSizeMsg) cmd = %v, want nil (the in-flight tick already keeps the clock going)", cmd)
	}

	if got, want := m.st.H, (termH-boardChromeRows)/2; got != want {
		t.Fatalf("board height = %d, want %d (half the terminal height %d less %d chrome rows)", got, want, termH, boardChromeRows)
	}
	if got, want := m.st.W, 2*((termH-boardChromeRows)/2); got != want {
		t.Fatalf("board width = %d, want %d (square on screen: cells are twice as tall as wide)", got, want)
	}

	// Fit height-wise: the play-phase stack (board frame + score line) must
	// stay inside the terminal, so nothing scrolls off the top.
	if got, want := strings.Count(m.View(), "\n")+1, termH; got > want {
		t.Fatalf("play phase View height = %d lines, want <= %d (stack must fit the terminal)", got, want)
	}

	// Centred left/right: every rendered line spans the full terminal
	// width — the board block is padded equally left and right.
	for i, line := range strings.Split(m.View(), "\n") {
		if w := lipgloss.Width(line); w != termW {
			t.Fatalf("View line %d width = %d, want %d (centred left/right)", i, w, termW)
		}
	}

	// The name-entry phase stacks one bordered row-set more (the prompt);
	// even then the whole stack must fit the terminal, so the board top
	// never clips.
	m.st.Over = true
	m.st.Score = 7 // empty store: anything qualifies
	if cmd := tickOnce(t, &m); cmd == nil || cmd() == nil {
		t.Fatal("Update(tick) after game over = nil cmd, want focus cmd")
	}
	if got, want := strings.Count(m.View(), "\n")+1, termH; got > want {
		t.Fatalf("name phase View height = %d lines, want <= %d (prompt stack must fit too)", got, want)
	}
}

// TestModel_VerticalMovesFullCadence covers the cadence choice: the head
// steps vertically every tick — the same cadence as horizontal (smooth) —
// at the cost of pixel-speed parity: up/down runs at twice the pixel speed
// of left/right (cells are twice as tall as wide).
func TestModel_VerticalMovesFullCadence(t *testing.T) {
	// Horizontal: the head steps every tick.
	m, _ := newTestModel(t)
	before := m.st.Piper[0] // {21,10} centred, heading DirRight
	for i := 0; i < 4; i++ {
		if cmd := tickOnce(t, &m); cmd == nil {
			t.Fatalf("tick %d: Update(tick) cmd = nil, want tick reschedule", i)
		}
	}
	if got, want := m.st.Piper[0], (image.Point{X: before.X + 4, Y: before.Y}); got != want {
		t.Fatalf("head = %v after 4 ticks, want %v (horizontal steps every tick)", got, want)
	}

	// Vertical: the head steps every tick too — full cadence, same cadence
	// as horizontal (smooth in both directions; pixel-speed parity is
	// sacrificed).
	m2, _ := newTestModel(t)
	m2.st.SetDir(DirUp)
	before2 := m2.st.Piper[0]
	for i := 0; i < 4; i++ {
		if cmd := tickOnce(t, &m2); cmd == nil {
			t.Fatalf("tick %d: Update(tick) cmd = nil, want tick reschedule", i)
		}
	}
	if got, want := m2.st.Piper[0], (image.Point{X: before2.X, Y: before2.Y - 4}); got != want {
		t.Fatalf("head = %v after 4 ticks, want %v (vertical steps every tick)", got, want)
	}
}

// TestModel_TickAfterResizeMovesOneCell covers the chain count: Init
// schedules the tick clock once, and the pty-req path rebuilds the board
// without scheduling a second tick — a second in-flight tickMsg would put
// two ticks through per interval, and the head would teleport 2 cells per
// perceptible redraw. One tickMsg past a resize moves the head exactly one
// cell, same cadence as a fresh board.
func TestModel_TickAfterResizeMovesOneCell(t *testing.T) {
	m, _ := newTestModel(t)
	if _, cmd := m.Update(tea.WindowSizeMsg{Width: 80, Height: 24}); cmd != nil {
		t.Fatalf("Update(WindowSizeMsg) cmd = %v, want nil (in-flight tick keeps the clock going)", cmd)
	}
	before := m.st.Piper[0] // re-centred on the new board
	if cmd := tickOnce(t, &m); cmd == nil {
		t.Fatal("Update(tick) cmd = nil, want the next tick")
	}
	if got, want := m.st.Piper[0], (image.Point{X: before.X + 1, Y: before.Y}); got != want {
		t.Fatalf("head = %v one tick past resize, want %v (one cell per redraw)", got, want)
	}
}

// TestModel_GameOver_ReplacesBoardWithTop10 covers the post-game handoff:
// once the run is over the board space is replaced by the top-10 leaderboard
// and the player's score line — the name prompt (D5) while the score is
// qualifying, the configurable post-game text (D2) once it is not.
func TestModel_GameOver_ReplacesBoardWithTop10(t *testing.T) {
	const headRune = string(glyphHead) // the rendered head glyph, gone with the board

	t.Run("qualifying score keeps the prompt", func(t *testing.T) {
		_, store := newTestStore(t)
		if err := store.Add("piper", 42); err != nil {
			t.Fatalf("Add: %v", err)
		}
		m := NewModel(Config{Text: placeholderText}, store,
			rand.New(rand.NewSource(1)))

		// During play the board is shown: the head is rendered.
		if got := m.View(); !strings.Contains(got, headRune) {
			t.Fatal("play phase View has no head glyph, want the board")
		}

		// The run just ended with a qualifying score (store holds one entry,
		// cap 10 — anything below the cap qualifies).
		m.st.Over = true
		m.st.Score = 7
		if cmd := tickOnce(t, &m); cmd == nil || cmd() == nil {
			t.Fatal("Update(tick) after game over = nil cmd, want focus cmd")
		}

		view := m.View()
		if strings.Contains(view, headRune) {
			t.Fatal("View after game over still renders the board, want the leaderboard in its place")
		}
		// The board space now carries the top 10 (name/score columns), the
		// player's score line and the name-entry prompt.
		for _, want := range []string{"piper", "42", "score: 7", namePrompt} {
			if !strings.Contains(view, want) {
				t.Fatalf("View after game over missing %q", want)
			}
		}
		// The question asks once: the input itself adds no second prompt
		// (a leading "name: " here would duplicate the box label).
		if got := strings.Count(view, "name: "); got != 0 {
			t.Fatalf("View renders %d inner name prompts, want 0 (the box label asks once)", got)
		}
	})

	t.Run("non-qualifying score keeps the post-game text", func(t *testing.T) {
		_, store := newTestStore(t)
		// Fill the store to its cap of 10: scores 1..10, lowest = 1, so a
		// score at or below it does not qualify.
		for i := 1; i <= 10; i++ {
			if err := store.Add("piper", i); err != nil {
				t.Fatalf("Add score %d: %v", i, err)
			}
		}
		m := NewModel(Config{Text: placeholderText}, store,
			rand.New(rand.NewSource(1)))

		m.st.Over = true
		m.st.Score = 0
		if cmd := tickOnce(t, &m); cmd != nil {
			t.Fatalf("Update(tick) cmd = %v, want nil (session waits for q/esc)", cmd)
		}
		if m.ph != phaseDone {
			t.Fatalf("phase = %d, want phaseDone", m.ph)
		}

		// Score screen: leaderboard + player's score — and NO closing
		// message under the scoreboard.
		view := m.View()
		if strings.Contains(view, headRune) {
			t.Fatal("View after game over still renders the board, want the leaderboard in its place")
		}
		for _, want := range []string{"piper", "score: 0"} {
			if !strings.Contains(view, want) {
				t.Fatalf("View after game over missing %q", want)
			}
		}
		if want := placeholderText; strings.Contains(view, want) {
			t.Fatalf("score screen renders the closing message, want it only as the final view:\n%q", view)
		}
		// No name is asked for a score that cannot make the top 10.
		if strings.Contains(view, namePrompt) {
			t.Fatal("View renders the name prompt, want the post-game text for a non-qualifier")
		}

		// The closing message reaches the screen only as the final view:
		// q/esc replace the whole stack with the text alone — the text's
		// only home is the final view, so the final View is exactly the
		// rendered text block plus the quit legend, nothing else.
		if cmd := press(t, &m, "q"); cmd != nil {
			t.Fatalf("Update(q) cmd = %v, want nil (final view replaces the stack)", cmd)
		}
		if m.ph != phaseText {
			t.Fatalf("phase = %d, want phaseText after dismissing the score screen", m.ph)
		}
		if got, want := m.View(), lipgloss.JoinVertical(lipgloss.Left,
			textStyle.Render(m.text), legendStyle.Render(quitLegend)); got != want {
			t.Fatalf("final view = %q, want the closing message alone + quit legend (%q)", got, want)
		}
	})
}

// TestModel_NonQualifies_Quits covers the non-qualifying branch of D5: a
// full store whose lowest entry beats the score quits without prompting.
func TestModel_NonQualifies_Quits(t *testing.T) {
	_, store := newTestStore(t)

	// Fill the store to its cap of 10: scores 1..10, lowest = 1.
	for i := 1; i <= 10; i++ {
		if err := store.Add("piper", i); err != nil {
			t.Fatalf("Add score %d: %v", i, err)
		}
	}

	m := NewModel(Config{Text: placeholderText}, store,
		rand.New(rand.NewSource(1)))

	// A score at or below the lowest entry does not qualify.
	m.st.Over = true
	m.st.Score = 0
	if store.Qualifies(m.st.Score) {
		t.Fatal("Qualifies(0) with a full store = true, want false")
	}

	if cmd := tickOnce(t, &m); cmd != nil {
		t.Fatalf("Update(tick) cmd = %v, want nil (post-game screen waits for the player)", cmd)
	}
	if m.ph != phaseDone {
		t.Fatalf("phase = %d, want phaseDone (no name entry for a non-qualifier)", m.ph)
	}
	// The post-game screen shows the closing message until the player
	// dismisses the scoreboard and game components: q, esc and ctrl+c first
	// replace the whole stack with the final message alone (nil cmd — nothing
	// self-closes), and only then do they end the session.
	for _, key := range []string{"q", "esc", "ctrl+c"} {
		m2 := NewModel(Config{Text: placeholderText}, store,
			rand.New(rand.NewSource(1)))
		m2.st.Over = true
		m2.st.Score = 0
		if cmd := tickOnce(t, &m2); cmd != nil {
			t.Fatalf("Update(tick) cmd = %v, want nil (score screen waits for dismissal)", cmd)
		}
		if cmd := press(t, &m2, key); cmd != nil {
			t.Fatalf("Update(%q) cmd = %v, want nil (stack replaced by the final message)", key, cmd)
		}
		if m2.ph != phaseText {
			t.Fatalf("phase = %d after %q, want phaseText (final message alone)", m2.ph, key)
		}
		if cmd := press(t, &m2, key); cmd == nil {
			t.Fatalf("Update(%q) cmd = nil on the final message, want tea.Quit", key)
		} else if got, want := cmd(), tea.Quit(); got != want {
			t.Fatalf("Update(%q) cmd = %T, want tea.QuitMsg", key, got)
		}
	}
	if got := len(store.Top()); got != 10 {
		t.Fatalf("store Top() len = %d, want 10 (no entry written)", got)
	}
	for _, e := range store.Top() {
		if e.Score == 0 {
			t.Fatalf("store Top() = %+v, want no entry for a non-qualifying score", e)
		}
	}
}
