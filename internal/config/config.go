// Package config loads the TOML configuration file (D2).
package config

import (
	"fmt"

	"github.com/BurntSushi/toml"
)

// Server holds SSH server settings.
type Server struct {
	Addr    string `toml:"addr"`
	HostKey string `toml:"host_key"`
}

// HighScores holds high-score store settings.
type HighScores struct {
	Path string `toml:"path"`
	Max  int    `toml:"max"`
}

// Config is the full application configuration as parsed from TOML.
type Config struct {
	Text       string     `toml:"text"` // configurable post-game text (D2)
	Server     Server     `toml:"server"`
	HighScores HighScores `toml:"highscores"`
}

// Defaults applied when the corresponding key is omitted from the file.
const (
	defaultText       = "Contact me: \nBrian Tracey\n\nbrian@brianwtracey.com\n\n+1 (484) 598-0646\n\nLinkedIn | GitHub"
	defaultServerAddr = ":2222"
	defaultHighMax    = 10
)

// Load parses the TOML config file at path and applies defaults for any
// omitted keys. It returns an error if the file cannot be read or decoded.
func Load(path string) (Config, error) {
	var cfg Config

	md, err := toml.DecodeFile(path, &cfg)
	if err != nil {
		return Config{}, fmt.Errorf("config: decode %s: %w", path, err)
	}

	if !md.IsDefined("text") {
		cfg.Text = defaultText
	}
	if !md.IsDefined("server", "addr") {
		cfg.Server.Addr = defaultServerAddr
	}
	if !md.IsDefined("highscores", "max") {
		cfg.HighScores.Max = defaultHighMax
	}

	return cfg, nil
}
