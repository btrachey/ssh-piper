package config

import (
	"os"
	"path/filepath"
	"testing"
)

// writeTOML writes body to a unique TOML file under dir and returns its path.
func writeTOML(t *testing.T, dir, name, body string) string {
	t.Helper()

	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	return path
}

func TestLoadParsesText(t *testing.T) {
	t.Parallel()

	const want = "placeholder text"
	path := writeTOML(t, t.TempDir(), "config.toml", "text = '"+want+"'\n")

	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load(%q) error: %v", path, err)
	}
	if got.Text != want {
		t.Errorf("Load parsed text = %q, want %q", got.Text, want)
	}
}

func TestLoadDefaultsAppliedWhenHighscoresMaxOmitted(t *testing.T) {
	t.Parallel()

	// [highscores].max omitted, and text / server.addr omitted as well so
	// that all three defaults are exercised in one parse.
	path := writeTOML(t, t.TempDir(), "config.toml", `
[server]
  addr     = ":2222"
  host_key = "./host_key.pem"
[highscores]
  path = "./highscores.json"
`)

	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load(%q) error: %v", path, err)
	}

	// Functionality under test: an omitted text key takes the configured
	// default (D2) — asserted against the default's single source of truth,
	// so this test never pins the content itself.
	if got.Text != defaultText {
		t.Errorf("Text default = %q, want the configured default %q", got.Text, defaultText)
	}
	if got.Server.Addr != ":2222" {
		t.Errorf("Server.Addr default = %q, want %q", got.Server.Addr, ":2222")
	}
	if got.HighScores.Max != 10 {
		t.Errorf("HighScores.Max default = %d, want %d", got.HighScores.Max, 10)
	}
}

func TestLoadErrorsOnMissingFile(t *testing.T) {
	t.Parallel()

	path := filepath.Join(t.TempDir(), "does-not-exist.toml")

	got, err := Load(path)
	if err == nil {
		t.Fatalf("Load(%q) = %+v, want error for missing file", path, got)
	}
	if got != (Config{}) {
		t.Errorf("Load(%q) returned zero-value config, want zero value on error", path)
	}
}
