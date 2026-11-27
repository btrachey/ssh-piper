package server

import (
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	ssh "golang.org/x/crypto/ssh"

	"github.com/btrachey/ssh-piper/internal/config"
	"github.com/btrachey/ssh-piper/internal/highscore"
)

// TestHandlerClosesConnectionOnQuit drives a second real SSH connection
// end-to-end — the connection-teardown counterpart of the centring test:
//
//  1. the piper walks into the right wall on its own (~1.8 s of 220 ms ticks),
//     so the run ends WITHOUT user keystrokes;
//  2. the server holds the connection open afterwards — the board space has
//     been replaced by the top-10 leaderboard and the player's score, and
//     nothing auto-closes; that score screen (leaderboard rows, score line)
//     must reach the wire while the connection is still open — and the
//     configurable post-game text (D2) must NOT be on the wire yet: it
//     renders only as the final view, never under the scoreboard;
//  3. the client's first q dismisses the stack without closing — the whole
//     score screen is replaced by the final message alone, which is the
//     text's first appearance on the wire (the connection stays open);
//  4. only the second press ends it: the moment the key reaches the server
//     the session channel is closed and the client's stream hits EOF.
//
// This is the evidence that "terminate the connection after q/esc" is
// implemented, not asserted: the stream must carry the post-game text BEFORE
// the connection terminates, and must terminate (EOF) within a second AFTER
// the second press — nothing blocks input in between, since the final
// message is built synchronously (one Render, no async display command)
// and Update forwards every keystroke to the play-phase key handler
// immediately.
func TestHandlerClosesConnectionOnQuit(t *testing.T) {
	dir := t.TempDir()
	hostKey := filepath.Join(dir, "host_key.pem")
	storePath := filepath.Join(dir, "highscores.json")

	// Fill the store to its cap of 10 (scores 1..10, lowest = 1) so the
	// run ends NON-qualifying: phaseDone renders immediately and the session
	// waits for q/esc instead of self-closing.
	store, err := highscore.LoadStore(storePath, 10)
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}
	for i := 1; i <= 10; i++ {
		if err := store.Add("piper", i); err != nil {
			t.Fatalf("Add score %d: %v", i, err)
		}
	}
	key, err := LoadOrGenerateHostKey(hostKey)
	if err != nil {
		t.Fatalf("LoadOrGenerateHostKey: %v", err)
	}

	cfg := config.Config{
		Text:       placeholderText,
		Server:     config.Server{HostKey: hostKey},
		HighScores: config.HighScores{Path: storePath, Max: 10},
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	ln.Close()
	cfg.Server.Addr = addr

	go func() { _ = Run(cfg, store, key) }()
	if err := waitReady(addr, 5*time.Second); err != nil {
		t.Fatalf("server did not bind: %v", err)
	}

	cli, err := ssh.Dial("tcp", addr, &ssh.ClientConfig{
		User:            "piper",
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
	})
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer cli.Close()

	sess, err := cli.NewSession()
	if err != nil {
		t.Fatalf("NewSession: %v", err)
	}
	defer sess.Close()

	// pty-req 80×24: board auto-sizes (16×8); the head starts mid-board
	// heading right and reaches the wall after ~8 ticks (220 ms each).
	if err := sess.RequestPty("xterm", 24, 80, nil); err != nil {
		t.Fatalf("RequestPty: %v", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	stdin, err := sess.StdinPipe()
	if err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	if err := sess.Shell(); err != nil {
		t.Fatalf("Shell: %v", err)
	}

	var mu sync.Mutex
	var stream []byte
	done := make(chan struct{})
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := stdout.Read(b)
			if n > 0 {
				mu.Lock()
				stream = append(stream, b[:n]...)
				mu.Unlock()
			}
			if err != nil {
				close(done)
				return
			}
		}
	}()

	// (1)+(2) Hold: wait past game over (~2 s of ticks) — the server must
	// keep the session open and stream the post-game screen instead.
	select {
	case <-done:
		mu.Lock()
		got := string(stream)
		mu.Unlock()
		t.Fatalf("stream ended before q was pressed — session self-closed; nothing auto-closes after game over (stream was %d bytes):\n%q", len(got), got)
	case <-time.After(3 * time.Second):
	}

	mu.Lock()
	got := string(stream)
	mu.Unlock()
	// The score screen reached the wire while the connection was still
	// open — leaderboard rows + player's score line, and the board grid
	// itself is gone. The closing message must NOT be on the wire yet: it
	// renders only as the final view, never under the scoreboard.
	for _, want := range []string{"piper", "score: 0"} {
		if !strings.Contains(got, want) {
			t.Fatalf("score-screen stream missing %q (connection still open):\nstream: %q", want, got)
		}
	}
	if want := placeholderText; strings.Contains(got, want) {
		t.Fatalf("score-screen stream already carries the closing message, want it only after the replace press:\nstream: %q", got)
	}

	// (3) First press dismisses the stack, closes nothing: q replaces the
	// scoreboard and game components with the final message alone — the
	// connection must survive it.
	if _, err := stdin.Write([]byte("q")); err != nil {
		t.Fatalf("write q: %v", err)
	}
	select {
	case <-done:
		t.Fatal("connection terminated on the first q, want the stack replaced by the final message")
	case <-time.After(300 * time.Millisecond):
	}

	// (3b) The replace rendered the final view — the closing message
	// reaches the wire only now, as the whole screen: the text's only home.
	mu.Lock()
	final := string(stream)
	mu.Unlock()
	if want := placeholderText; !strings.Contains(final, want) {
		t.Fatalf("final-view stream missing %q (the text's only home):\nstream: %q", want, final)
	}

	// (4) Second press ends the session: server closes the session channel,
	// client stream hits EOF.
	if _, err := stdin.Write([]byte("esc")); err != nil {
		t.Fatalf("write esc: %v", err)
	}
	start := time.Now()
	select {
	case <-done: // stream EOFed = server closed the session channel
	case <-time.After(time.Second):
		t.Fatal("connection still open 1s after esc, want terminated")
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("connection terminated after %v, want within 1s of esc", d)
	}
}
