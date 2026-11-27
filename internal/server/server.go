// Package server hosts the SSH server that streams the Bubbletea game
// to connecting clients (D5). One fresh game model per SSH connection,
// one shared high-score store across all connections.
package server

import (
	cryptorand "crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math/rand"
	"os"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	gossh "github.com/gliderlabs/ssh"
	ssh "golang.org/x/crypto/ssh"

	"github.com/btrachey/ssh-piper/internal/config"
	"github.com/btrachey/ssh-piper/internal/game"
	"github.com/btrachey/ssh-piper/internal/highscore"
)

// hostKeyBits is the RSA key size generated for a fresh server identity.
const hostKeyBits = 2048

// Run starts the SSH server on cfg.Server.Addr and serves until it
// fails. hostKey is the shared server identity (see LoadOrGenerateHostKey);
// every connection authenticates openly and runs its own game against the
// shared store.
//
// The gliderlabs/ssh wrapper builds its own golang.org/x/crypto/ssh server
// config per connection (see gossh.ServerConfigCallback): the callback hands
// back a fresh *ssh.ServerConfig carrying the shared host key and the
// open-access public-key callback, so every session shares one server
// identity. handler is passed as the second (Handler) argument, the config
// callback as a functional Option.
func Run(cfg config.Config, store *highscore.Store, hostKey ssh.Signer) error {
	// Open access: any client key is accepted without further checks.
	openAccess := func(ssh.ConnMetadata, ssh.PublicKey) (*ssh.Permissions, error) {
		return &ssh.Permissions{Extensions: map[string]string{"pubkey": "anon"}}, nil
	}

	// One shared server identity for every connection: the persisted host
	// key is installed once via Server.HostSigners (below), and the open-
	// access public-key callback is handed to a fresh x/crypto/ssh server
	// config per session by scb.
	scb := func(gossh.Context) *ssh.ServerConfig {
		sc := &ssh.ServerConfig{}
		sc.PublicKeyCallback = openAccess
		return sc
	}

	return gossh.ListenAndServe(cfg.Server.Addr, handler(cfg, store),
		// HostSigners is the supported host-key path: pre-populating it
		// with the persisted signer keeps ensureHostSigner from minting a
		// fresh random key per process, so every connection — and every
		// server restart — presents the same identity and clients can pin
		// once, then reconnect without a host-key change warning.
		gossh.Option(func(srv *gossh.Server) error {
			srv.HostSigners = append(srv.HostSigners, hostKey)
			srv.ServerConfigCallback = scb
			return nil
		}),
	)
}

// handler returns the per-connection session handler. Each SSH session
// spawns ONE fresh tea program: a unique game per connection, sharing the
// store.
func handler(cfg config.Config, store *highscore.Store) gossh.Handler {
	return func(s gossh.Session) {
		defer s.Close()

		r := rand.New(rand.NewSource(time.Now().UnixNano()))
		m := game.NewModel(game.Config{Text: cfg.Text}, store, r)
		p := tea.NewProgram(&m, // *game.Model implements tea.Model (Update has a pointer receiver)
			tea.WithInput(s),  // read keystrokes from the SSH session stream
			tea.WithOutput(s)) // stream the TUI back to the client terminal

		// Over SSH the terminal size arrives through the SSH protocol
		// (pty-req + window-change), not a stdout TTY query: bubbletea
		// can only self-report size when output is a TTY file, which the
		// session stream never is. Push the reported char cols/rows into
		// the model's resize path so the board auto-sizes to the client
		// terminal and centres square on screen.
		if pty, winCh, ok := s.Pty(); ok {
			go func() {
				// p.msgs is unbuffered and Send blocks until the event
				// loop receives, so these hand off once Run starts consuming.
				p.Send(tea.WindowSizeMsg{Width: pty.Window.Width, Height: pty.Window.Height})
				for win := range winCh { // window-change resizes
					p.Send(tea.WindowSizeMsg{Width: win.Width, Height: win.Height})
				}
			}()
		}

		p.Run() // one fresh Model per connection
	}
}

// LoadOrGenerateHostKey loads the PEM RSA host key at path so main.go can
// pass it to Run. If the file is absent it generates a fresh 2048-bit RSA
// key, persists it to path (so all connections share one server identity
// across restarts), and returns the parsed signer.
func LoadOrGenerateHostKey(path string) (ssh.Signer, error) {
	pemBytes, err := os.ReadFile(path)
	if err == nil {
		signer, perr := ssh.ParsePrivateKey(pemBytes)
		if perr != nil {
			return nil, fmt.Errorf("server: parse host key %s: %w", path, perr)
		}
		return signer, nil
	}
	if !os.IsNotExist(err) {
		return nil, fmt.Errorf("server: read host key %s: %w", path, err)
	}

	key, gerr := rsa.GenerateKey(cryptorand.Reader, hostKeyBits)
	if gerr != nil {
		return nil, fmt.Errorf("server: generate host key: %w", gerr)
	}
	block := pem.EncodeToMemory(&pem.Block{
		Type:  "RSA PRIVATE KEY",
		Bytes: x509.MarshalPKCS1PrivateKey(key),
	})
	if werr := os.WriteFile(path, block, 0o600); werr != nil {
		return nil, fmt.Errorf("server: write host key %s: %w", path, werr)
	}

	signer, perr := ssh.ParsePrivateKey(block)
	if perr != nil {
		return nil, fmt.Errorf("server: parse generated host key: %w", perr)
	}
	return signer, nil
}
