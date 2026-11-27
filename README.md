# ssh-piper

A Snake-style Bubbletea TUI you play **over SSH**: steer the Pied Piper,
collect eighth notes — a single eighth note (`♪`, U+266A) or a beamed pair
(`♫`, U+266B), picked at random — instead of mice, and chase a top-10
high-score slot. The server (`main.go` + `internal/server`) accepts SSH
connections and runs **one fresh game per connection** against a shared,
persisted high-score store.

## Build and run

```bash
go build && ./ssh-piper -config ./config.toml
```

`go build` produces the `./ssh-piper` binary. The single flag is
`-config <path>`, which points at the TOML config file (default
`./config.toml`).

## Connect

The server listens on `:2222` by default (`server.addr`), so any SSH user
connects with:

```bash
ssh -p 2222 <user>@<host>
```

Access is open — any client key is accepted, and a missing host key file is
auto-generated (2048-bit RSA, persisted to `server.host_key` so all
connections share one server identity).

## Controls

Keys read from `internal/game/model.go` (`handleKey`):

| Key(s)                  | Action |
|-------------------------|--------|
| `↑` / `k` / `w`         | Steer up |
| `↓` / `j` / `s`         | Steer down |
| `←` / `h` / `a`         | Steer left |
| `→` / `l` / `d`         | Steer right |
| `q` / `ctrl+c` / `esc`  | Display the final message — press again to end the connection |
| `esc` / `ctrl+c` (at name prompt) | Quit from the name-entry prompt — score is **not** recorded (`q` still types a rune there) |
| `r`                     | Restart after game over (fresh 20×10 board) |

180° reversals are ignored — the piper can never turn back on itself.
Hitting a wall **or** yourself ends the game.

## Movement

Terminal cells are roughly **twice as tall as wide**, so one cell up/down
covers about twice the on-screen distance of one cell left/right at equal
cadence. The piper **steps vertically every tick** — the same cadence as
horizontal, so motion is smooth in every direction — at the cost of pixel
speed: up/down runs at twice the on-screen speed of left/right.

## Board sizing

The board auto-adjusts to the reported terminal size: it takes **half the
available terminal height** — half of the terminal height less the chrome
stacked with it (board frame, score line and name prompt rows), so the
whole stack fits the terminal with room to spare and nothing clips at the
top — and stays **square on
screen** — terminal cells are roughly twice as tall as wide, so a square
grid needs cols = 2×rows — and the whole game block is **centred
left/right** in the terminal. A resize re-fits the board (the game restarts
on the new board). Before a terminal size is reported (e.g. non-TTY use)
the default 20×10 board applies.

## Config file reference (D2)

TOML format; parsed by `internal/config/config.go`. Sample in `config.toml`:

```toml
text = """
Contact me: 
Brian Tracey

brian@brianwtracey.com

+1 (484) 598-0646

LinkedIn | GitHub"""

[server]
  addr     = ":2222"
  host_key = "./host_key.pem"

[highscores]
  path = "./highscores.json"
  max  = 10
```

| Key              | Default                          | Meaning |
|------------------|----------------------------------|---------|
| `text`           | `Contact me: \nBrian Tracey\n\nbrian@brianwtracey.com\n\n+1 (484) 598-0646\n\nLinkedIn \| GitHub` | Post-game text shown on game over (D2) |
| `server.addr`    | `:2222`                          | SSH server listen address |
| `server.host_key`| *(no code default; set via file)* | PEM RSA host key path; generated at that path if absent |
| `highscores.path`| *(no code default; set via file)* | JSON file for the shared top-10 store; missing file = empty store |
| `highscores.max` | `10`                             | Max persisted high-score entries |

## Top 10

Qualifying scores (fewer than 10 entries stored, or a score beating the
current lowest — `Store.Qualifies` in `internal/highscore/store.go`) prompt
**name entry** after game over: type a name (≤20 chars) and press `enter` to
commit. Entries are stored **sorted** descending by score, **capped at 10**,
and **persisted across sessions** (atomically written JSON, shared by every
SSH connection). Once the game is over the board space is **replaced** by
the current top-10 leaderboard, above the player's score line and the name
prompt while qualifying — the board grid itself is gone, so you see the
scores you're chasing. The configurable post-game text (D2) does **not**
render under the scoreboard — it appears only as the **final view**:
`q`/`esc` first **replace the whole stack** with the text alone (scoreboard
and game components gone), and only a second `q`/`esc` ends the session.
Nothing auto-closes.
