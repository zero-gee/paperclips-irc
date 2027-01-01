package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateRefusesPlaintextSASL(t *testing.T) {
	cfg := Default()
	cfg.ServerHost = "irc.example.net"
	cfg.UseTLS = false
	cfg.RequireSASL = true
	cfg.AllowInsecurePlaintextSASL = false
	cfg.SASLUsername = "bot"
	cfg.SASLPassword = "secret"
	cfg.Channels = []string{"#paperclips"}
	cfg.Normalize()

	if err := cfg.Validate(); err == nil {
		t.Fatal("expected Validate to refuse SASL PLAIN without TLS")
	}

	cfg.AllowInsecurePlaintextSASL = true
	if err := cfg.Validate(); err != nil {
		t.Fatalf("expected explicit allow_insecure_plaintext_sasl to pass, got: %v", err)
	}
}

func TestPasswordFilePermissionsAndRedaction(t *testing.T) {
	dir := t.TempDir()
	pwPath := filepath.Join(dir, "sasl.pass")
	if err := os.WriteFile(pwPath, []byte("super-secret-pw\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := Default()
	cfg.ServerHost = "irc.example.net"
	cfg.SASLPasswordFile = pwPath
	if err := cfg.LoadSecret(); err == nil {
		t.Fatal("expected LoadSecret to reject 0644 password file")
	}

	if err := os.Chmod(pwPath, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := cfg.LoadSecret(); err != nil {
		t.Fatalf("expected 0600 password file to load, got: %v", err)
	}
	if cfg.SASLPassword != "super-secret-pw" {
		t.Fatalf("unexpected password: %q", cfg.SASLPassword)
	}
	if strings.Contains(cfg.RedactedString(), "super-secret-pw") {
		t.Fatal("RedactedString leaked SASL password!")
	}
}

func TestRejectsCRLFInjectionInConfig(t *testing.T) {
	cfg := Default()
	cfg.ServerHost = "irc.example.net"
	cfg.SASLUsername = "bot"
	cfg.SASLPassword = "ok\r\nJOIN #evil"
	cfg.Normalize()
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected CRLF in SASLPassword to fail validation")
	}

	cfg.SASLPassword = "ok"
	cfg.Nick = "bot\nQUIT"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected LF in Nick to fail validation")
	}

	cfg.Nick = "PaperclipsBot"
	cfg.Channels = []string{"#good", "nohash"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected invalid channel name to fail validation")
	}
}
