package bot

import (
	"strings"
	"sync"
	"testing"
	"time"

	"paperclips-irc/internal/config"
	"paperclips-irc/internal/irc"
	"paperclips-irc/internal/store"
)

type captureSender struct {
	mu   sync.Mutex
	msgs []string
}

func (c *captureSender) SendReply(cmd, target, text string, allowIRCFormat bool) error {
	c.mu.Lock()
	c.msgs = append(c.msgs, cmd+" "+target+" :"+text)
	c.mu.Unlock()
	return nil
}

func (c *captureSender) last() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.msgs) == 0 {
		return ""
	}
	return c.msgs[len(c.msgs)-1]
}

func (c *captureSender) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.msgs)
}

func TestBotAuthRateLimitAndAdmin(t *testing.T) {
	cfg := config.Default()
	cfg.ServerHost = "irc.test"
	cfg.AuthMode = "account"
	cfg.AdminAccounts = []string{"adminacc"}
	cfg.PerUserBurst = 2
	cfg.PerUserRatePerSec = 0.5
	cfg.Channels = []string{"#paperclips"}
	cfg.Normalize()

	st := store.NewShardedStore(100)
	snd := &captureSender{}
	r := NewRouter(cfg, st, snd, nil)
	now := time.Unix(1000, 0)

	// Unauthenticated user cannot play.
	r.ProcessDirect(irc.IncomingEvent{Target: "#paperclips", Nick: "Anon", Account: "", Text: "!start", Time: now})
	if !strings.Contains(snd.last(), "identify") {
		t.Fatalf("expected auth prompt, got %q", snd.last())
	}

	// Authenticated user can start and clip.
	r.ProcessDirect(irc.IncomingEvent{Target: "#paperclips", Nick: "Alice", Account: "alice", Text: "!start", Time: now})
	if !strings.Contains(snd.last(), "Welcome to Universal Paperclips") {
		t.Fatalf("expected welcome, got %q", snd.last())
	}
	r.ProcessDirect(irc.IncomingEvent{Target: "#paperclips", Nick: "Alice", Account: "alice", Text: "!clip 10", Time: now})
	if !strings.Contains(snd.last(), "+10 clip") {
		t.Fatalf("expected +10 clip, got %q", snd.last())
	}

	// Burst exceeded -> rate limit warning, then flood ignore silences replies.
	before := snd.count()
	r.ProcessDirect(irc.IncomingEvent{Target: "#paperclips", Nick: "Alice", Account: "alice", Text: "!clip 1", Time: now})
	afterFirstRL := snd.count()
	if afterFirstRL != before+1 || !strings.Contains(snd.last(), "Slow down") {
		t.Fatalf("expected 1 rate limit notice, got %q", snd.last())
	}
	for i := 0; i < 15; i++ {
		r.ProcessDirect(irc.IncomingEvent{Target: "#paperclips", Nick: "Alice", Account: "alice", Text: "!clip 1", Time: now})
	}
	if snd.count() != afterFirstRL {
		t.Fatalf("expected flood-ignored hits to emit zero replies, got %d extra", snd.count()-afterFirstRL)
	}

	// Admin authorization uses account, not nick.
	r.ProcessDirect(irc.IncomingEvent{Target: "#paperclips", Nick: "adminacc", Account: "notadmin", Text: "!admin stats", Time: now})
	if !strings.Contains(snd.last(), "Unauthorized") {
		t.Fatalf("expected spoofing nick to fail admin check, got %q", snd.last())
	}
	r.ProcessDirect(irc.IncomingEvent{Target: "#paperclips", Nick: "RealAdmin", Account: "adminacc", Text: "!admin stats", Time: now})
	if !strings.Contains(snd.last(), "Players:1") {
		t.Fatalf("expected admin stats, got %q", snd.last())
	}
}
