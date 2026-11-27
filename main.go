// Command ssh-piper serves a Bubbletea snake-style game over SSH.
package main

import (
	"flag"
	"fmt"
	"os"

	"github.com/btrachey/ssh-piper/internal/config"
	"github.com/btrachey/ssh-piper/internal/highscore"
	"github.com/btrachey/ssh-piper/internal/server"
)

// die reports a fatal error to stderr and exits with status 1.
func die(err error) {
	fmt.Fprintln(os.Stderr, "ssh-piper:", err)
	os.Exit(1)
}

func main() {
	path := flag.String("config", "./config.toml", "path to TOML config")
	flag.Parse()

	cfg, err := config.Load(*path)
	if err != nil {
		die(err)
	}

	store, err := highscore.LoadStore(cfg.HighScores.Path, cfg.HighScores.Max)
	if err != nil {
		die(err)
	}

	hostKey, err := server.LoadOrGenerateHostKey(cfg.Server.HostKey)
	if err != nil {
		die(err)
	}

	if err := server.Run(cfg, store, hostKey); err != nil {
		die(err)
	}
}
