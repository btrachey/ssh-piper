// Package game also hosts the bubbletea Model that composes the pure
// snake rules (State) with the shared high-score store and the
// configurable post-game text. It is the only file in this package that
// imports bubbletea, lipgloss and bubbles.
package game

import (
	"fmt"
	"image"
	"math/rand"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/lipgloss/table"

	"github.com/btrachey/ssh-piper/internal/highscore"
)

// Config carries the per-connection settings the Model needs. Phase 7
// (internal/server) builds one of these per SSH connection and hands it to
// NewModel together with the shared high-score store.
type Config struct {
	Text string // configurable post-game text (D2)
}

// phase is the model's UI phase (D5: play, then optional name entry).
type phase int

const (
	phasePlay phase = iota
	phaseEnterName
	phaseDone
	phaseText
)

// Speed ramp (D4): the tick interval shrinks as the score grows until it
// bottoms out at minSpeed.
const (
	baseSpeed      = 220 * time.Millisecond
	minSpeed       = 95 * time.Millisecond
	speedPerNote   = 6 * time.Millisecond
	nameInputWidth = 20
)

// namePrompt is the name-entry question (D5), rendered beside the input.
const namePrompt = "Enter your name for the top 10: "

// legends label the keys the player can press right now: the game screen
// labels the controls (steer/quit keys), the post-game screens label the
// one pair that moves them on (q/esc — replace the stack, then end).
const (
	playLegend = "arrows/hjkl/wasd — steer   q/esc/ctrl+c — quit"
	quitLegend = "press q/esc to quit"
)

// cellAspect is the assumed terminal-cell aspect ratio (height/width):
// monospace cells are roughly twice as tall as wide, so a grid that is
// square on screen needs cols = cellAspect×rows. The 20×10 default board
// (D4) encodes the same convention (20 = 2×10). The SSH transport reports
// only char cols/rows (gliderlabs Pty{Term, Window{Width,Height int}}
// drops the pty-req pixel dims), so the ratio is a documented constant
// rather than a probe of live font metrics.
const cellAspect = 2

// boardChromeRows is the vertical chrome View stacks with the board: the
// rounded board frame adds a border row top and bottom, the score line is
// bordered too (top + bottom border + one content row), and once the score
// qualifies the name prompt adds the same three rows again. Sizing the
// board must reserve these rows or the stack overflows the terminal and
// clips at the top.
const boardChromeRows = 2 + 3 + 3

// Board glyphs (D3: piper head/body, eighth notes instead of mice). The
// piper head is the treble clef 𝄞 (U+1D11E); body segments show the single
// eighth note ♪ (U+266A) in body colour, and the notes behind the head —
// the eaten notes, kept in eat order — render the same runes in note
// colour, picked at spawn.
const (
	glyphHead = '𝄞' // U+1D11E treble clef
	glyphBody = '♪' // U+266A — same rune as a single note; body vs note colour
	glyphOpen = ' '
)

var (
	headStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("213"))
	bodyStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("207"))
	noteStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("220"))
	openStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("240"))

	// lipgloss border frame around the board.
	boardStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("205")).
			Padding(0, 1)

	scoreStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("63")).
			Padding(0, 1).
			Bold(true).
			Foreground(lipgloss.Color("220"))

	textStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("240")).
			Padding(0, 1).
			Italic(true).
			Foreground(lipgloss.Color("240")).
		// The bwt.sh card centres every line (h1/.info p/.social a all
		// inherit text-align: center); centring the block reproduces the
		// page's alignment, its blank lines the even section gaps.
		Align(lipgloss.Center)

	promptStyle = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(lipgloss.Color("38")).
			Padding(0, 1)

	// legendStyle renders the legend lines (dim, frameless) under the game
	// screen and the post-game screens.
	legendStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("240"))

	// Top-10 leaderboard table (D5) rendered beside the board.
	nameTableHeader = lipgloss.NewStyle().
			Foreground(lipgloss.Color("205")).
			Bold(true)

	nameTableRow = lipgloss.NewStyle().
			Foreground(lipgloss.Color("220"))
)

// tickMsg is the message sent on every game tick (D4 speed ramp).
type tickMsg time.Time

// Model is the bubbletea Model for one game session: it composes the pure
// rules State, the shared high-score store and the name-entry input.
type Model struct {
	st    *State
	store *highscore.Store // shared across connections (D5)
	text  string           // configurable post-game text (D2)
	speed time.Duration
	ph    phase
	name  textinput.Model
	rnd   *rand.Rand

	tw int // terminal width reported via WindowSizeMsg; 0 = unknown
	th int // terminal height reported via WindowSizeMsg; 0 = unknown
}

// NewModel returns a Model ready to play on a fresh board. cfg carries the
// post-game text, store is the shared top-10 store (D5) and rnd seeds the
// note placement / speed-ramp randomness (D4).
func NewModel(cfg Config, store *highscore.Store, r *rand.Rand) Model {
	name := textinput.New()
	name.Prompt = "" // empty: the surrounding box label (namePrompt) already asks for the name
	name.CharLimit = 20
	name.Width = nameInputWidth

	return Model{
		st:    NewState(DefaultWidth, DefaultHeight, r),
		store: store,
		text:  cfg.Text,
		speed: baseSpeed,
		ph:    phasePlay,
		name:  name,
		rnd:   r,
	}
}

// Init starts the tick clock.
func (m Model) Init() tea.Cmd {
	return m.tick()
}

// tick schedules the next game tick at the current (score-ramped) speed.
func (m Model) tick() tea.Cmd {
	return tea.Tick(m.speed, func(t time.Time) tea.Msg { return tickMsg(t) })
}

// Update drives the phase machine: the play phase takes ticks and
// steering keystrokes, the name-entry phase (D5) forwards keystrokes to the
// focused textinput.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if m.ph == phaseEnterName {
		return m.updateNameEntry(msg)
	}

	switch msg := msg.(type) {
	case tickMsg:
		return m.updateTick()
	case tea.KeyMsg:
		return m.handleKey(msg)
	case tea.WindowSizeMsg:
		return m.resize(msg)
	}
	return m, nil
}

// updateNameEntry is the name-entry handler (D5): runes, backspace and tab
// are forwarded to the focused textinput; enter commits the name to the
// shared store and shows the closing message until the player quits (q/esc).
func (m *Model) updateNameEntry(msg tea.Msg) (tea.Model, tea.Cmd) {
	k, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil // only keystrokes matter once the run is over
	}

	if k.String() == "enter" {
		return m.commitName()
	}

	// Quit from the name-entry prompt (D5): esc/ctrl+c end the session
	// without recording the score. q still types a rune — the name may
	// contain "q" — so quit here uses the other two play-phase keys.
	switch k.String() {
	case "esc", "ctrl+c":
		return m, tea.Quit
	}

	name, cmd := m.name.Update(k)
	m.name = name
	return m, cmd
}

// commitName writes the entered name with the finished score into the shared
// top-10 store (D5) and shows the closing message (D2); the session ends
// only when the player quits there (q/esc).
func (m *Model) commitName() (tea.Model, tea.Cmd) {
	if err := m.store.Add(m.name.Value(), m.st.Score); err != nil {
		// The run still ends; a failed persist surfaces on the input.
		m.name.Err = err
	}
	m.ph = phaseDone
	m.name.Blur()
	return m, nil
}

// handleKey is the play-phase key handler: q/ctrl+c/esc first show the
// final message (D2) — only a second press there ends the session — arrows
// and hjkl/wasd steer, and r restarts once the run is over. On the score
// screen (phaseDone) the same keys replace the scoreboard and game
// components with the final message; on the final message (phaseText) they
// end the session.
func (m *Model) handleKey(k tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch k.String() {
	case "q", "ctrl+c", "esc":
		if m.ph != phaseText {
			// The play phase and the score screen both hand the player the
			// final message (D2) instead of closing — the closing message
			// always displays before a session ends; a second q/esc ends it.
			m.ph = phaseText
			return m, nil
		}
		return m, tea.Quit
	case "up", "k", "w":
		m.st.SetDir(DirUp)
	case "down", "j", "s":
		m.st.SetDir(DirDown)
	case "left", "h", "a":
		m.st.SetDir(DirLeft)
	case "right", "l", "d":
		m.st.SetDir(DirRight)
	case "r":
		if m.st.Over && m.ph == phasePlay {
			m.restart()
			return m, nil // in-flight tick keeps the clock going; no second chain
		}
	}
	return m, nil
}

// updateTick handles one tick: game-over detection and phase transition,
// otherwise advance the rules and reschedule at the new speed.
func (m *Model) updateTick() (tea.Model, tea.Cmd) {
	if m.ph == phaseText {
		// The final message is already up: the game is frozen underneath
		// it (View ignores State there), so stepping the rules is wasted
		// work — and the game-over path below would flip the phase back to
		// phaseDone under the player's fingers. No rescheduled tick: the
		// chain dies with the board.
		return m, nil
	}

	if m.st.Over {
		// Game over: a qualifying score prompts a name entry (D5), anything
		// else shows the closing message (D2) until the player quits (q/esc).
		if m.store.Qualifies(m.st.Score) {
			m.ph = phaseEnterName
			return m, m.name.Focus()
		}
		m.ph = phaseDone
		return m, nil
	}

	if ate := m.st.Step(); ate {
		// D4: speed ramps down (faster) with score, floored at minSpeed.
		if s := baseSpeed - time.Duration(m.st.Score)*speedPerNote; s > minSpeed {
			m.speed = s
		} else {
			m.speed = minSpeed
		}
	}

	// Reschedule; when the piper just died the next tick performs the
	// phase transition above.
	return m, m.tick()
}

// resize re-fits the board to the reported terminal size: the board fills
// the available terminal height (terminal height less the chrome View
// stacks with it) and stays square on screen — terminal cells are roughly
// twice as tall as wide, so square-on-screen means cols = 2×rows. The game
// restarts on the new board (old coordinates would not fit it).
// resize handles a terminal resize: record the reported size and rebuild
// the board to fit it — the game is never live-played across a resize
// (mutating State.W/H mid-game risks instant wall-death, so an honest reset
// is preferred), and the reset game inherits the in-flight tick: Init
// already scheduled the clock once, and a second scheduled tick would put
// two ticks through per interval — the head would teleport cells. The
// clock never stops either way.
func (m *Model) resize(msg tea.WindowSizeMsg) (tea.Model, tea.Cmd) {
	m.tw, m.th = msg.Width, msg.Height
	w, h := m.boardSize()
	m.st = NewState(w, h, m.rnd)
	m.speed = baseSpeed
	m.ph = phasePlay
	m.name.Reset()
	return m, nil
}

// boardSize returns the board dimensions that fit the reported terminal
// size: height takes half the available height (terminal height less the
// chrome View stacks with it, boardChromeRows, halved), width is doubled
// so the grid stays square on screen (cellAspect, above), capped at the
// terminal width. Before a terminal size is reported the default 20×10
// board (D4) applies.
func (m Model) boardSize() (w, h int) {
	if m.th <= 0 {
		return DefaultWidth, DefaultHeight
	}
	h = (m.th - boardChromeRows) / 2
	if h < 1 {
		h = 1
	}
	w = cellAspect * h
	if w > m.tw {
		w = m.tw
	}
	return w, h
}

// restart puts the model back into a fresh game on a fresh board.
func (m *Model) restart() {
	w, h := m.boardSize()
	m.st = NewState(w, h, m.rnd)
	m.speed = baseSpeed
	m.ph = phasePlay
	m.name.Reset()
}

// View renders the play phase [][]rune grid inside the rounded border frame
// plus the score line. Once the run is over the board space is replaced by
// the top-10 leaderboard from the shared store, above the player's score
// line; the name prompt (D5) renders under the score when the score
// qualifies. The configurable post-game text (D2) never renders beside the
// scoreboard — it exists only as the final view: q/esc replace the whole
// stack with the text alone (phaseText), which the player then ends (q/esc).

// socialLinks mirrors the web page's .social block: each link text carries
// its own href (as in <a href="URL">LinkedIn</a>), so hrefs are code data
// keyed on link text — the config text keeps only the visible words.
var socialLinks = []struct{ text, href string }{
	{"LinkedIn", "https://linkedin.com/in/brianwtracey"},
	{"GitHub", "https://github.com/btrachey"},
}

// linkified wraps each page-link text inside text with its href as an OSC 8
// hyperlink — the terminal's analogue of an anchor: a browser turns
// <a href> into a clickable link, the terminal turns the same pair into a
// clickable link. The sequences are zero-width (x/ansi strips them for
// width maths), so the card frame still aligns.
func linkified(text string) string {
	for _, l := range socialLinks {
		link := "\x1b]8;;" + l.href + "\x07" + l.text + "\x1b]8;;\x07"
		text = strings.ReplaceAll(text, l.text, link)
	}
	return text
}

func (m Model) View() string {
	var stack string
	switch m.ph {
	case phaseDone:
		// Game over, non-qualifying: the board space is replaced by the
		// top-10 and the player's score — the closing message (D2) is NOT
		// part of this screen (it renders only as the final view, below).
		stack = lipgloss.JoinVertical(lipgloss.Left,
			m.leaderboard(),
			m.scoreLine(),
			legendStyle.Render(quitLegend),
		)
	case phaseText:
		// The final view, reached from the score screen only: the whole
		// screen is the closing message (D2) — the text's only home —
		// until the player ends it (q/esc). The social line renders as
		// terminal hyperlinks, like the page's anchors.
		stack = lipgloss.JoinVertical(lipgloss.Left,
			textStyle.Render(linkified(m.text)),
			legendStyle.Render(quitLegend),
		)
	case phaseEnterName:
		// Game over, qualifying: same replacement, plus the name-entry
		// prompt under the player's score (D5).
		stack = lipgloss.JoinVertical(lipgloss.Left,
			m.leaderboard(),
			m.scoreLine(),
			promptStyle.Render(namePrompt+m.name.View()),
			legendStyle.Render(quitLegend),
		)
	default:
		stack = lipgloss.JoinVertical(lipgloss.Left,
			boardStyle.Render(m.board()),
			m.scoreLine(),
			legendStyle.Render(playLegend),
		)
	}

	// Centre the game block left/right: the board already fills the
	// available terminal height, so what remains is the horizontal centring
	// of the square, full-height board.
	return lipgloss.NewStyle().
		Width(m.tw).Align(lipgloss.Center).MaxWidth(m.tw).
		Render(stack)
}

// leaderboard renders the current top-10 from the shared store as a lipgloss
// table (D5), replacing the board space once the run is over so players see
// the scores they are chasing (or, after committing a name, just set).
func (m Model) leaderboard() string {
	ents := m.store.Top()

	rows := make([][]string, 0, len(ents))
	for _, e := range ents {
		rows = append(rows, []string{e.Name, strconv.Itoa(e.Score)})
	}

	return table.New().
		Headers("name", "score").
		Rows(rows...).
		StyleFunc(func(row, col int) lipgloss.Style {
			if row == table.HeaderRow {
				return nameTableHeader
			}
			return nameTableRow
		}).
		Render()
}

// scoreLine is the score readout under the board.
func (m Model) scoreLine() string {
	return scoreStyle.Render(fmt.Sprintf("score: %d", m.st.Score))
}

// board renders the [][]rune grid: piper head 𝄞 (U+1D11E), body ♪
// (U+266A) — the notes behind the head render the eaten glyphs in eat
// order, so whichever one gets eaten stays in the trail; the render shows
// the world exactly as State sees it.
func (m Model) board() string {
	var b strings.Builder
	for y := 0; y < m.st.H; y++ {
		for x := 0; x < m.st.W; x++ {
			p := image.Point{X: x, Y: y}
			switch {
			case m.isNote(x, y):
				b.WriteString(noteStyle.Render(string(m.noteRune(x, y))))
			case m.st.At(p):
				if m.isHead(x, y) {
					b.WriteString(headStyle.Render(string(glyphHead)))
				} else {
					b.WriteString(bodyStyle.Render(string(m.bodyRune(x, y))))
				}
			default:
				b.WriteString(openStyle.Render(string(glyphOpen)))
			}
		}
		if y < m.st.H-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

func (m Model) isNote(x, y int) bool {
	for _, n := range m.st.Notes {
		if n.X == x && n.Y == y {
			return true
		}
	}
	return false
}

func (m Model) isHead(x, y int) bool {
	return len(m.st.Piper) > 0 && m.st.Piper[0].X == x && m.st.Piper[0].Y == y
}

// noteRune returns the glyph the note at (x, y) shows — single eighth
// note or beamed pair, whichever was picked at spawn.
func (m Model) noteRune(x, y int) rune {
	for _, n := range m.st.Notes {
		if n.X == x && n.Y == y {
			return n.Glyph
		}
	}
	return 0
}

// bodyRune returns the glyph the body segment at (x, y) renders: the k-th
// body segment behind the head shows the k-th eaten note — the notes
// behind the head read as the eaten notes, in eat order.
func (m Model) bodyRune(x, y int) rune {
	for i, p := range m.st.Piper {
		if p.X == x && p.Y == y && i > 0 {
			if k := i - 1; k < len(m.st.Eaten) {
				return m.st.Eaten[k]
			}
			return glyphBody
		}
	}
	return glyphBody
}
