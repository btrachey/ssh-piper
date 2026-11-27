# SSH Pied Piper — Implementation Plan (Go + Bubbletea, SSH server)

> Game (`idea.md`): a **Snake-style** TUI you play **over SSH**. You steer the Pied Piper
> and collect **eighth notes** (`♪`, U+266A) instead of mice. Go + bubbletea.
> On game over show **score + configurable text**.
>
> Confirmed decisions (2025-11-26):
> - **D1** module path `github.com/btrachey/ssh-piper`; GitHub repo **already created**:
>   `github.com/btrachey/ssh-piper` (public).
> - **D2** configurable text comes from a **config file** (TOML), not CLI flags.
> - **D3** classic Snake: hit a **wall OR yourself** ⇒ game over.
> - **D4** 40×20 board, speed ramps with score.
> - **D5** **actual SSH server** streams a **unique game per connection**; **high scores persist
>   across sessions**, capped at **top 10**; a **new top-10 score prompts a name entry**.

Execute **phase-by-phase**; each phase has exact files/commands and a `verify` gate. Do not
advance until the current `verify` passes. Never edit this plan file.

---

## 0. Ground rules for every subagent

- Toolchain: **Go 1.25.3** (`go version` → `go1.25.3 darwin/arm64`). No cgo, no external services.
- Pinned deps (verified latest):
  | module | version | import path |
  |--------|---------|-------------|
  | bubbletea | `v1.3.10` | `github.com/charmbracelet/bubbletea` |
  | lipgloss | `v1.1.0` | `github.com/charmbracelet/lipgloss` |
  | bubbles (textinput) | `v1.0.0` | `github.com/charmbracelet/bubbles/textinput` |
  | gliderlabs/ssh | `v0.3.8` | `github.com/gliderlabs/ssh` (wraps `golang.org/x/crypto/ssh`) |
  | BurntSushi/toml | `v1.6.0` | `github.com/BurntSushi/toml` |
- After every phase run `gofmt -l .` (must be empty) and `go vet ./...` (must be clean) before verify.
- **Architecture shape:** the server (`main.go` + `internal/server`) owns the accept loop and
  spawns **one bubbletea `Model` per SSH connection**. Game rules live in pure, TTY-free functions
  (`internal/game/snake.go`) so they're unit-testable. High scores are **shared** across all
  connections via one mutex-guarded store (`internal/highscore`).

## Final file tree

```
ssh-piper/
├── go.mod / go.sum
├── main.go                          # load config, init store, start ssh server
├── config.toml                      # sample config file (D2)
├── cmd/                           # (reserved; keep empty) 
└── internal/
    ├── config/   config.go  config_test.go
    ├── highscore/ store.go   store_test.go
    ├── server/   server.go  server_test.go     # gliderlabs/ssh accept loop + per-conn handler
    └── game/     snake.go snake_test.go        # pure rules
                model.go model_test.go          # bubbletea Model (play + name-entry)
```

---

## Phase 1 — Module scaffold

**Files:** `go.mod`, `go.sum`
```bash
cd /Users/brian.tracey/Repos/personal/ssh-piper
go mod init github.com/btrachey/ssh-piper
go get github.com/charmbracelet/bubbletea@v1.3.10
go get github.com/charmbracelet/lipgloss@v1.1.0
go get github.com/charmbracelet/bubbles@v1.0.0
go get github.com/gliderlabs/ssh@v0.3.8
go get github.com/BurntSushi/toml@v1.6.0
```
**verify:** `go mod download all && go list -m all | grep -E 'bubbletea|lipgloss|bubbles|gliderlabs|toml'` lists all five pinned versions.

---

## Phase 2 — Config file loader (D2) — `internal/config/config.go`

`package config`, stdlib + `toml` only.
```go
type Server struct{ Addr, HostKey string }
type HighScores struct{ Path string; Max int }
type Config struct {
    Text       string      `toml:"text"`       // configurable post-game text (D2)
    Server     Server      `toml:"server"`
    HighScores HighScores  `toml:"highscores"`
}
func Load(path string) (Config, error)   // toml.DecodeFile(path,&cfg); apply defaults:
                                          // Text default "Well done! The piper plays on. ♪"
                                          // Server.Addr default ":2222"; HighScores.Max default 10
```
`config.toml` sample:
```toml
text = "Well done! The piper plays on. ♪"
[server]
  addr     = ":2222"
  host_key = "./host_key.pem"
[highscores]
  path = "./highscores.json"
  max  = 10
```
**verify:** `go test ./internal/config/ -v` — `config_test.go` writes a TOML to `t.TempDir()`
and asserts `Load` parses `text`, applies defaults when `[highscores].max` omitted, and errors
on a missing file.

---

## Phase 3 — High-score store (shared, top-10, persisted) — `internal/highscore/store.go`

`package highscore`, stdlib only (`encoding/json`, `os`, `sync`, `sort`).
```go
type Entry struct { Name string `json:"name"`; Score int `json:"score"`; At int64 `json:"at"` }
type Store struct {
    mu    sync.RWMutex
    path  string
    max   int                 // 10 (D5)
    ents  []Entry             // kept sorted desc by Score
}
func LoadStore(path string, max int) (*Store, error)   // reads JSON file; missing file => empty (not fatal)
func (s *Store) Qualifies(score int) bool             // len<max  OR  score > lowest
func (s *Store) Add(name string, score int) error    // insert sorted, truncate to max, persist atomically
func (s *Store) Top() []Entry                        // copy, safe for concurrent readers
```
Concurrency: `Add`/`Top`/`Qualifies` all take the mutex — the store is **shared across all
SSH connections** (D5). Persist writes JSON to `s.path` (temp file + rename for atomicity).
**verify:** `go test ./internal/highscore/ -race -v` — `store_test.go`: add 12 entries ⇒ `Top()`
has len 10, sorted desc; `Qualifies` true when <10 or beats lowest, false when at 10 and ≤ lowest;
`LoadStore` round-trips a file written by a prior `Add`.

---

## Phase 4 — Pure game rules (D3/D4) — `internal/game/snake.go`

`package game`, **stdlib only** (`image`, `math/rand`). No bubbletea import ⇒ TTY-free testable.
```go
type Dir int
const (DirUp Dir = iota; DirDown; DirLeft; DirRight)   // DirRight = start heading

type Note struct{ X, Y int }
type State struct {
    Piper []image.Point   // head at [0]; len==1 at start
    Notes []Note          // len 1 here
    Dir   Dir
    Score int
    Over  bool
    W, H  int             // default 40 x 20 (D4)
    Rand  *rand.Rand
}
func NewState(w, h int, r *rand.Rand) *State    // one note, piper centered
func (s *State) SetDir(d Dir)                    // ignore 180° reversal
func (s *State) Step() (ate bool)                // advance 1; wall/self => Over (D3); eat=>grow,Score++,respawn note
func (s *State) At(p image.Point) bool           // head-collision helper for View
```
Rules (D3): out-of-bounds head ⇒ `Over`; head onto any body cell ⇒ `Over`. Eating grows by 1, `Score++`.
**verify:** `go test ./internal/game/ -run 'TestStep|TestSetDir' -v` green — cover straight move, eat-grow, wall-death, self-death, no-reverse.

---

## Phase 5 — Bubbletea Model, play phase — `internal/game/model.go`

`package game`, imports bubbletea, lipgloss, `image`, `time`, `math/rand`, and `highscore`.
Model composes `*State` **and** the shared store + config text + name-entry state.
```go
type phase int
const (phasePlay phase = iota; phaseEnterName; phaseDone)

type Model struct {
    st    *State
    store *highscore.Store            // shared (D5)
    text  string                      // configurable post-game text (D2)
    speed time.Duration
    ph    phase
    name  textinput.Model            // github.com/charmbracelet/bubbles/textinput (Phase 6)
    ...
}
func NewModel(cfg Config, store *highscore.Store, r *rand.Rand) Model
func (m Model) Init() tea.Cmd                      // m.tick()
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd)
func (m Model) View() string
```
Update (play phase):
- `tea.KeyMsg`: `q`/`ctrl+c`/`esc` ⇒ `tea.Quit`; arrows/`hjkl`/`wasd` ⇒ `st.SetDir(...)`;
  `r` after game over ⇒ fresh state.
- `tickMsg`: if `st.Over` ⇒ transition to **name-entry** iff `store.Qualifies(st.Score)` else **done**.
  Else `st.Step()`; on eat recompute `speed = max(minSpeed, baseSpeed - Score*step)` (D4);
  reschedule via `tea.Tick(speed, ...)`.

View (play/done): `[][]rune` grid H×W; piper head `●`, body `▓`; note as **`♪`**; `lipgloss`
border frame; score line. In **done** phase render `m.text` (configurable text) under the score.
**verify:** `go build ./internal/...` compiles.

---

## Phase 6 — Name-entry phase (D5) — still `internal/game/model.go`

When a run ends with a qualifying score, `ph=phaseEnterName` and the model focuses a
`textinput` (`github.com/charmbracelet/bubbles/textinput`) for the player's name.
Update in `phaseEnterName`:
- forward runes/Backspace/Tab to `m.name.Update(msg)`;
- `enter` ⇒ `m.store.Add(m.name.Value(), m.st.Score)` ⇒ set `ph=phaseDone` ⇒ `tea.Quit`.
View in `phaseEnterName`: prompt `Enter your name for the top 10: ` + `m.name.View()`.
Also render the current **top-10 leaderboard** (`store.Top()` → `lipgloss` table) beside the board
so players see what they're chasing (persistence is observable).
**verify:** `go test ./internal/game/ -run TestModel -race -v` — `model_test.go` (no TTY, drive `Update`):
`TestModel_KeyQuits`, `TestModel_TickMovesHead`, `TestModel_Qualifies_EntersName` (qualifying
score + `enter` writes an entry to a temp store via `t.TempDir()`), `TestModel_NonQualifies_Quits`.

---

## Phase 7 — SSH server host (D5) — `internal/server/server.go`

`package server`, imports `github.com/gliderlabs/ssh` (alias `gossh "github.com/gliderlabs/ssh"`
for the handler type) + `golang.org/x/crypto/ssh` for `ServerConfig`/host key + bubbletea + `game` + `highscore`.
```go
func Run(cfg config.Config, store *highscore.Store, hostKey crypto.Signer) error {
    sc := &gossh.ServerConfig{}
    sc.AddHostKey(hostKey)                         // rsa key from cfg.Server.HostKey (gen if absent)
    sc.PublicKeyCallback = func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error){
        return &ssh.Permissions{Extensions: map[string]string{"pubkey": "anon"}}, nil // open access
    }
    return gossh.ListenAndServe(cfg.Server.Addr, sc, handler(cfg, store))
}

func handler(cfg config.Config, store *highscore.Store) gossh.Handler {  // = func(ssh.Session)
    return func(s ssh.Session) {
        defer s.Close()
        r := rand.New(rand.NewSource(time.Now().UnixNano()))
        m := game.NewModel(game.Config{Text: cfg.Text}, store, r)
        p := tea.NewProgram(m,
            tea.WithInput(s),        // read keystrokes from the SSH session stream
            tea.WithOutput(s))       // stream the TUI back to the client terminal
        p.Run()                      // one fresh Model per connection (unique game per conn)
    }
}
```
Host key: on boot, load PEM RSA key from `cfg.Server.HostKey`; if absent, generate 2048-bit RSA,
persist to that path (so all connections share one server identity).
**verify:** `go build ./internal/server/` compiles; `go vet ./internal/server/` clean.

---

## Phase 8 — Entrypoint — `main.go`

`package main`, wires everything (no CLI flags; config path via `-config`, default `./config.toml`):
```go
func main() {
    path := flag.String("config", "./config.toml", "path to TOML config")
    flag.Parse()
    cfg, err := config.Load(*path);            if err != nil { die(err) }   // D2
    store, err := highscore.LoadStore(cfg.HighScores.Path, cfg.HighScores.Max)
    if err != nil { die(err) }                                              // top-10 store (D5)
    key := mustLoadOrGenHostKey(cfg.Server.HostKey)                         // rsa
    if err := server.Run(cfg, store, key); err != nil { die(err) }
}
```
**verify:** `go build -o /tmp/ssh-piper . && go vet ./... && gofmt -l .` — clean, empty format list.

---

## Phase 9 — README + manual smoke

`README.md`: build/run (`go build && ./ssh-piper -config ./config.toml`), connect
(`ssh -p 2222 <user>@<host>`), controls table, config-file reference (D2), top-10 note.
Manual smoke (parent agent runs after all phases):
```bash
go run . -config ./config.toml &                 # starts ssh server on :2222
ssh -o StrictHostKeyChecking=no -p 2222 localhost  # connect -> TUI game
```
**verify:** `gofmt -l .` empty; `go vet ./...` clean; `go test ./... -race` green; connect and
confirm a 40×20 board renders with a `♪`.

---

## Acceptance checklist (parent verifies before calling done)

- [ ] `go vet ./...` clean, `gofmt -l .` empty, `go test ./... -race` green
- [ ] `go mod init` used path `github.com/btrachey/ssh-piper`; repo `github.com/btrachey/ssh-piper` exists
- [ ] Per-connection **unique** game (two concurrent `ssh` clients = two independent pipers)
- [ ] Arrows/`hjkl`/`wasd` steer; 180° reversals ignored
- [ ] Eating `♪` grows piper, score+1; wall **or** self ends game (classic snake)
- [ ] On game over: score + **config-file** text render
- [ ] Qualifying (≤10th) score prompts **name entry**; stored, sorted, capped at **10**, persisted across sessions
- [ ] `q`/`ctrl+c`/`esc` quit; `r` restart
