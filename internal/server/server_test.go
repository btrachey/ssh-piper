package server

import (
	"fmt"
	"math/rand"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	ssh "golang.org/x/crypto/ssh"

	"github.com/btrachey/ssh-piper/internal/config"
	"github.com/btrachey/ssh-piper/internal/game"
	"github.com/btrachey/ssh-piper/internal/highscore"
)

// waitReady polls addr until something accepts a TCP connection there.
func waitReady(addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("tcp", addr, 50*time.Millisecond)
		if err == nil {
			c.Close()
			return nil
		}
		time.Sleep(5 * time.Millisecond)
	}
	return fmt.Errorf("no listener on %s within %s", addr, timeout)
}

// placeholderText stands in for the configured end-game text (D2) in tests:
// the assertions care that the text reaches the wire, never its content.
const placeholderText = "placeholder text"

// TestHandlerCentersBoardForPTYSize drives one real SSH connection
// end-to-end: the client requests a pty 80 cols × 24 rows, so the handler
// must feed that size into the model's resize path — the board renders full
// height, square on screen (cols = 2×rows = 48), and the whole block is
// centred left/right inside the 80-col window.
//
// The expected bytes are not typed by hand: they are the score line the
// game model itself renders for an 80×24 window (identical in both frames,
// so bubbletea's diff renderer does write it when the resize re-renders),
// padded to the centring column. That column depends only on the reported
// window size, not on the per-connection random source.
//
// This is the regression for the uncentred board: over SSH bubbletea never
// self-reports a window size (output is the session stream, not a TTY
// file), so without the pty-req feed the model keeps the uncentred 40×20
// default board, the score line sits at a different column, and the stream
// never contains this view.
func TestHandlerCentersBoardForPTYSize(t *testing.T) {
	dir := t.TempDir()
	hostKey := filepath.Join(dir, "host_key.pem")
	storePath := filepath.Join(dir, "highscores.json")

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	ln.Close()

	store, err := highscore.LoadStore(storePath, 10)
	if err != nil {
		t.Fatalf("LoadStore: %v", err)
	}
	key, err := LoadOrGenerateHostKey(hostKey)
	if err != nil {
		t.Fatalf("LoadOrGenerateHostKey: %v", err)
	}

	cfg := config.Config{
		Text:       placeholderText,
		Server:     config.Server{Addr: addr, HostKey: hostKey},
		HighScores: config.HighScores{Path: storePath, Max: 10},
	}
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

	// pty-req with char cols/rows: 80 cols × 24 rows (h=24, w=80).
	if err := sess.RequestPty("xterm", 24, 80, nil); err != nil {
		t.Fatalf("RequestPty: %v", err)
	}
	stdout, err := sess.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := sess.Shell(); err != nil {
		t.Fatalf("Shell: %v", err)
	}

	// Sample the server's stream for 2 s — the resize re-render appears
	// immediately, well before the piper walks into the right wall on its
	// own (~3.4 s), so the game phase never changes under the test.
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
	select {
	case <-done: // stream ended early
	case <-time.After(2 * time.Second):
	}
	sess.Close()
	cli.Close()

	mu.Lock()
	got := string(stream)
	mu.Unlock()

	// Expected bytes: the score line as the model itself renders it for an
	// 80×24 window — same string in both frames (so the diff renderer
	// writes it), at the centring column that only the pty-req feed can
	// produce.
	m := game.NewModel(game.Config{Text: cfg.Text}, store, rand.New(rand.NewSource(1)))
	m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	view := strings.ReplaceAll(m.View(), "\n", "\r\n") // renderer writes \r\n
	lines := strings.Split(view, "\r\n")
	if len(lines) == 0 {
		t.Fatalf("model view for 80×24 window is empty:\n%q", view)
	}
	want := lines[len(lines)-3] // score line: last three rows are the score box

	if !strings.Contains(got, want) {
		t.Fatalf("server stream missing centred score line (got %d bytes, want row %d bytes):\nstream: %q\nwant:   %q", len(got), len(want), got, want)
	}
}
