package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"runtime"
	"strings"
)

// Config holds all runtime configuration for the Paperclips IRCv3 bot.
// Secrets are never exposed through JSON serialization or RedactedString.
type Config struct {
	// IRC connection settings
	ServerHost                 string `json:"server_host"`
	ServerPort                 int    `json:"server_port"`
	UseTLS                     bool   `json:"use_tls"`
	TLSInsecureSkipVerify      bool   `json:"tls_insecure_skip_verify"`
	AllowInsecurePlaintextSASL bool   `json:"allow_insecure_plaintext_sasl"`
	RequireSASL                bool   `json:"require_sasl"`

	// Identity & SASL settings
	Nick             string `json:"nick"`
	Username         string `json:"username"`
	Realname         string `json:"realname"`
	SASLUsername     string `json:"sasl_username"`
	SASLAuthzID      string `json:"sasl_authz_id"`
	SASLPasswordEnv  string `json:"sasl_password_env"`
	SASLPasswordFile string `json:"sasl_password_file"`
	SASLPassword     string `json:"-"`

	// Channels & Bot behavior
	Channels           []string `json:"channels"`
	CommandPrefix      string   `json:"command_prefix"`
	AuthMode           string   `json:"auth_mode"`
	AdminAccounts      []string `json:"admin_accounts"`
	ReplyMode          string   `json:"reply_mode"`
	AnnounceMilestones bool     `json:"announce_milestones"`
	MilestoneChannel   string   `json:"milestone_channel"`

	// Scaling & Rate Limits
	MaxPlayers         int     `json:"max_players"`
	WorkerCount        int     `json:"worker_count"`
	InboundQueueSize   int     `json:"inbound_queue_size"`
	OutboundQueueSize  int     `json:"outbound_queue_size"`
	OutboundRatePerSec float64 `json:"outbound_rate_per_sec"`
	OutboundBurst      int     `json:"outbound_burst"`
	FloodExempt        bool    `json:"flood_exempt"`
	PerUserRatePerSec  float64 `json:"per_user_rate_per_sec"`
	PerUserBurst       int     `json:"per_user_burst"`
	PingIntervalSec    int     `json:"ping_interval_sec"`
	PingTimeoutSec     int     `json:"ping_timeout_sec"`

	// Persistence & Engine scheduling
	DataDir               string `json:"data_dir"`
	SaveIntervalSec       int    `json:"save_interval_sec"`
	TickIntervalSec       int    `json:"tick_interval_sec"`
	LeaderboardRefreshSec int    `json:"leaderboard_refresh_sec"`
}

// Default returns a Config populated with secure, production-ready defaults.
func Default() Config {
	return Config{
		ServerPort:            6697,
		UseTLS:                true,
		RequireSASL:           true,
		Nick:                  "PaperclipsBot",
		Username:              "paperclips",
		Realname:              "Universal Paperclips IRC Bot",
		SASLPasswordEnv:       "IRC_SASL_PASSWORD",
		CommandPrefix:         "!",
		AuthMode:              "account",
		ReplyMode:             "notice",
		AnnounceMilestones:    true,
		MaxPlayers:            5000,
		WorkerCount:           0,
		InboundQueueSize:      4096,
		OutboundQueueSize:     4096,
		OutboundRatePerSec:    0.8,
		OutboundBurst:         4,
		FloodExempt:           false,
		PerUserRatePerSec:     1.0,
		PerUserBurst:          4,
		PingIntervalSec:       60,
		PingTimeoutSec:        30,
		DataDir:               "./data",
		SaveIntervalSec:       30,
		TickIntervalSec:       5,
		LeaderboardRefreshSec: 15,
	}
}

// Load reads a JSON config file, applies defaults, resolves the SASL password
// from file or environment variable, and validates the resulting configuration.
func Load(path string) (Config, error) {
	cfg := Default()

	data, err := os.ReadFile(path)
	if err != nil {
		return cfg, fmt.Errorf("read config %q: %w", path, err)
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return cfg, fmt.Errorf("parse config %q: %w", path, err)
	}

	if err := cfg.LoadSecret(); err != nil {
		return cfg, err
	}
	cfg.Normalize()
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// LoadSecret loads SASLPassword from SASLPasswordFile (checking file permissions)
// or falls back to the environment variable named by SASLPasswordEnv.
func (c *Config) LoadSecret() error {
	if c.SASLPassword != "" {
		return nil
	}
	if c.SASLPasswordFile != "" {
		info, err := os.Stat(c.SASLPasswordFile)
		if err != nil {
			return fmt.Errorf("stat sasl_password_file %q: %w", c.SASLPasswordFile, err)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("sasl_password_file %q must be a regular file", c.SASLPasswordFile)
		}
		if perm := info.Mode().Perm(); perm&0o077 != 0 {
			return fmt.Errorf("sasl_password_file %q has overly permissive mode %04o; must not be group/world accessible (e.g. 0600)", c.SASLPasswordFile, perm)
		}
		f, err := os.Open(c.SASLPasswordFile)
		if err != nil {
			return fmt.Errorf("open sasl_password_file %q: %w", c.SASLPasswordFile, err)
		}
		raw, err := io.ReadAll(io.LimitReader(f, 4097))
		_ = f.Close()
		if err != nil {
			return fmt.Errorf("read sasl_password_file %q: %w", c.SASLPasswordFile, err)
		}
		if len(raw) > 4096 {
			return fmt.Errorf("sasl_password_file %q exceeds maximum size of 4096 bytes", c.SASLPasswordFile)
		}
		// Trim only a single trailing newline pair if present; preserve intentional whitespace.
		pw := strings.TrimSuffix(string(raw), "\r\n")
		pw = strings.TrimSuffix(pw, "\n")
		c.SASLPassword = pw
		return nil
	}
	if c.SASLPasswordEnv != "" {
		c.SASLPassword = os.Getenv(c.SASLPasswordEnv)
	}
	return nil
}

// Normalize fills in derived defaults after parsing.
func (c *Config) Normalize() {
	if c.Username == "" {
		c.Username = strings.ToLower(c.Nick)
	}
	if c.Realname == "" {
		c.Realname = "Universal Paperclips IRC Bot"
	}
	if c.SASLUsername == "" {
		c.SASLUsername = c.Nick
	}
	if c.WorkerCount <= 0 {
		c.WorkerCount = runtime.NumCPU()
		if c.WorkerCount < 2 {
			c.WorkerCount = 2
		}
	}
	if c.CommandPrefix == "" {
		c.CommandPrefix = "!"
	}
	if c.AuthMode == "" {
		c.AuthMode = "account"
	}
	c.AuthMode = strings.ToLower(c.AuthMode)
	if c.ReplyMode == "" {
		c.ReplyMode = "notice"
	}
	c.ReplyMode = strings.ToLower(c.ReplyMode)
	if c.MilestoneChannel == "" && len(c.Channels) > 0 {
		c.MilestoneChannel = c.Channels[0]
	}
	if c.DataDir == "" {
		c.DataDir = "./data"
	}
}

// Validate enforces security invariants and parameter sanity.
func (c *Config) Validate() error {
	if strings.TrimSpace(c.ServerHost) == "" {
		return errors.New("server_host is required")
	}
	if containsBadTokenChars(c.ServerHost) {
		return errors.New("server_host contains invalid control or whitespace characters")
	}
	if c.ServerPort < 1 || c.ServerPort > 65535 {
		return fmt.Errorf("server_port %d out of range [1..65535]", c.ServerPort)
	}
	if c.RequireSASL && !c.UseTLS && !c.AllowInsecurePlaintextSASL {
		return errors.New("refusing SASL PLAIN without TLS; set use_tls=true (recommended) or explicitly set allow_insecure_plaintext_sasl=true for local testing only")
	}
	if c.Nick == "" || containsBadTokenChars(c.Nick) {
		return errors.New("nick is required and must not contain whitespace or control characters")
	}
	if c.Username != "" && containsBadTokenChars(c.Username) {
		return errors.New("username must not contain whitespace or control characters")
	}
	if containsCRLFOrNul(c.Realname) {
		return errors.New("realname must not contain CR, LF, or NUL")
	}
	if c.RequireSASL {
		if c.SASLUsername == "" || containsBadTokenChars(c.SASLUsername) {
			return errors.New("sasl_username is required when require_sasl=true and must not contain whitespace or control characters")
		}
		if c.SASLPassword == "" {
			return errors.New("SASL password is required when require_sasl=true (set via sasl_password_env or sasl_password_file)")
		}
		if containsCRLFOrNul(c.SASLPassword) {
			return errors.New("SASL password must not contain CR, LF, or NUL")
		}
		if containsCRLFOrNul(c.SASLAuthzID) {
			return errors.New("sasl_authz_id must not contain CR, LF, or NUL")
		}
	}
	for _, ch := range c.Channels {
		if !isValidChannelName(ch) {
			return fmt.Errorf("invalid channel %q: must start with '#' or '&' and contain no whitespace, comma, BEL, or control chars", ch)
		}
	}
	if c.MilestoneChannel != "" && !isValidChannelName(c.MilestoneChannel) {
		return fmt.Errorf("invalid milestone_channel %q", c.MilestoneChannel)
	}
	if c.AuthMode != "account" && c.AuthMode != "nick" {
		return fmt.Errorf("invalid auth_mode %q: must be \"account\" or \"nick\"", c.AuthMode)
	}
	if c.ReplyMode != "notice" && c.ReplyMode != "channel" && c.ReplyMode != "privmsg" {
		return fmt.Errorf("invalid reply_mode %q: must be \"notice\", \"channel\", or \"privmsg\"", c.ReplyMode)
	}
	if c.MaxPlayers < 1 || c.MaxPlayers > 100000 {
		return fmt.Errorf("max_players %d out of range [1..100000]", c.MaxPlayers)
	}
	if c.InboundQueueSize < 16 {
		return fmt.Errorf("inbound_queue_size %d must be >= 16", c.InboundQueueSize)
	}
	if c.OutboundQueueSize < 16 {
		return fmt.Errorf("outbound_queue_size %d must be >= 16", c.OutboundQueueSize)
	}
	if math.IsNaN(c.OutboundRatePerSec) || math.IsInf(c.OutboundRatePerSec, 0) || c.OutboundRatePerSec <= 0 {
		return fmt.Errorf("outbound_rate_per_sec %.2f must be a finite number > 0", c.OutboundRatePerSec)
	}
	if c.OutboundBurst < 1 {
		return fmt.Errorf("outbound_burst %d must be >= 1", c.OutboundBurst)
	}
	if math.IsNaN(c.PerUserRatePerSec) || math.IsInf(c.PerUserRatePerSec, 0) || c.PerUserRatePerSec <= 0 {
		return fmt.Errorf("per_user_rate_per_sec %.2f must be a finite number > 0", c.PerUserRatePerSec)
	}
	if c.PerUserBurst < 1 {
		return fmt.Errorf("per_user_burst %d must be >= 1", c.PerUserBurst)
	}
	if c.PingIntervalSec < 5 {
		return fmt.Errorf("ping_interval_sec %d must be >= 5", c.PingIntervalSec)
	}
	if c.PingTimeoutSec < 5 {
		return fmt.Errorf("ping_timeout_sec %d must be >= 5", c.PingTimeoutSec)
	}
	if c.SaveIntervalSec < 5 {
		return fmt.Errorf("save_interval_sec %d must be >= 5", c.SaveIntervalSec)
	}
	if c.TickIntervalSec < 1 {
		return fmt.Errorf("tick_interval_sec %d must be >= 1", c.TickIntervalSec)
	}
	if c.LeaderboardRefreshSec < 1 {
		return fmt.Errorf("leaderboard_refresh_sec %d must be >= 1", c.LeaderboardRefreshSec)
	}
	if c.CommandPrefix == "" || containsBadTokenChars(c.CommandPrefix) {
		return errors.New("command_prefix must be non-empty and contain no whitespace or control characters")
	}
	if strings.TrimSpace(c.DataDir) == "" || strings.IndexByte(c.DataDir, 0) >= 0 {
		return errors.New("data_dir must be non-empty and must not contain NUL")
	}
	return nil
}

func isValidChannelName(ch string) bool {
	if len(ch) < 2 || (ch[0] != '#' && ch[0] != '&') {
		return false
	}
	for i := 0; i < len(ch); i++ {
		b := ch[i]
		if b <= 0x20 || b == 0x7f || b == ',' || b == 0x07 {
			return false
		}
	}
	return true
}

// EffectiveWorkers returns the worker count (safe even if Normalize was not called).
func (c *Config) EffectiveWorkers() int {
	if c.WorkerCount > 0 {
		return c.WorkerCount
	}
	n := runtime.NumCPU()
	if n < 2 {
		return 2
	}
	return n
}

// RedactedString returns a human-readable summary with all secrets masked.
func (c *Config) RedactedString() string {
	pwState := "<empty>"
	if c.SASLPassword != "" {
		pwState = "[REDACTED]"
	}
	return fmt.Sprintf(
		"server=%s:%d tls=%t skip_verify=%t require_sasl=%t nick=%s sasl_user=%s sasl_pass=%s auth_mode=%s reply_mode=%s channels=%v max_players=%d workers=%d flood_exempt=%t out_rate=%.2f/s data_dir=%s",
		c.ServerHost, c.ServerPort, c.UseTLS, c.TLSInsecureSkipVerify, c.RequireSASL,
		c.Nick, c.SASLUsername, pwState, c.AuthMode, c.ReplyMode, c.Channels,
		c.MaxPlayers, c.EffectiveWorkers(), c.FloodExempt, c.OutboundRatePerSec, c.DataDir,
	)
}

func containsCRLFOrNul(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\r' || s[i] == '\n' || s[i] == 0 {
			return true
		}
	}
	return false
}

func containsBadTokenChars(s string) bool {
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b <= 0x20 || b == 0x7f {
			return true
		}
	}
	return false
}
