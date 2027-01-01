package bot

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"paperclips-irc/internal/config"
	"paperclips-irc/internal/irc"
	"paperclips-irc/internal/store"
)

// Sender abstracts outbound IRC message sending (satisfied by *irc.Client and tests).
type Sender interface {
	SendReply(cmd, target, text string, allowIRCFormat bool) error
}

// RouterStats exposes lock-free ingestion telemetry.
type RouterStats struct {
	Processed     int64
	DroppedQueue  int64
	RateLimited   int64
	FloodIgnored  int64
	UnauthBlocked int64
}

// rateLimitKey separates authenticated accounts from unauthenticated nicks
// without allocating a prefixed string on every event.
type rateLimitKey struct {
	isAccount bool
	id        string
}

type userBucket struct {
	tokens      float64
	lastRefill  time.Time
	rejects     int
	rejectStart time.Time
	ignoreUntil time.Time
}

// Router handles per-user rate limiting, temporary flood ignores, authentication,
// bounded worker dispatch, and milestone announcement throttling.
type Router struct {
	cfg    config.Config
	store  *store.ShardedStore
	sender Sender
	log    *slog.Logger

	admins     map[string]struct{}
	maxBuckets int

	workerChs []chan irc.IncomingEvent
	wg        sync.WaitGroup

	rlMu    sync.Mutex
	buckets map[rateLimitKey]*userBucket

	msMu   sync.Mutex
	lastMS time.Time

	processed     atomic.Int64
	droppedQueue  atomic.Int64
	rateLimited   atomic.Int64
	floodIgnored  atomic.Int64
	unauthBlocked atomic.Int64
}

// NewRouter creates a bounded worker pool router for IRC game commands.
// Each worker owns a dedicated sharded channel so commands from the same player
// execute strictly in FIFO order while scaling concurrently across all cores.
func NewRouter(cfg config.Config, st *store.ShardedStore, sender Sender, logger *slog.Logger) *Router {
	if logger == nil {
		logger = slog.Default()
	}
	admins := make(map[string]struct{}, len(cfg.AdminAccounts))
	for _, a := range cfg.AdminAccounts {
		admins[strings.ToLower(a)] = struct{}{}
	}
	qSize := cfg.InboundQueueSize
	if qSize < 16 {
		qSize = 16
	}
	workers := cfg.EffectiveWorkers()
	perWorkerCap := qSize / workers
	if perWorkerCap < 64 {
		perWorkerCap = 64
	}
	workerChs := make([]chan irc.IncomingEvent, workers)
	for i := range workerChs {
		workerChs[i] = make(chan irc.IncomingEvent, perWorkerCap)
	}
	maxBuckets := cfg.MaxPlayers * 4
	if maxBuckets < 20000 {
		maxBuckets = 20000
	}
	return &Router{
		cfg:        cfg,
		store:      st,
		sender:     sender,
		log:        logger,
		admins:     admins,
		maxBuckets: maxBuckets,
		workerChs:  workerChs,
		buckets:    make(map[rateLimitKey]*userBucket, 512),
	}
}

// Start launches the fixed worker pool and rate-limiter cleanup goroutine.
func (r *Router) Start(ctx context.Context) {
	for i := range r.workerChs {
		ch := r.workerChs[i]
		r.wg.Add(1)
		go func() {
			defer r.wg.Done()
			for {
				select {
				case <-ctx.Done():
					return
				case ev := <-ch:
					r.handleEvent(ev)
				}
			}
		}()
	}

	// Periodic cleanup of stale per-user rate limit entries (prevents OOM from drive-by nicks).
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		ticker := time.NewTicker(60 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				r.cleanupBuckets(now)
			}
		}
	}()
}

// Wait blocks until all worker goroutines have exited.
func (r *Router) Wait() {
	r.wg.Wait()
}

func fnv1aLower(s string) uint64 {
	const offset64 = 14695981039346656037
	const prime64 = 1099511628211
	h := uint64(offset64)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		h ^= uint64(c)
		h *= prime64
	}
	return h
}

// Enqueue submits an incoming IRC event non-blockingly to the player's sharded worker queue.
// Drops cleanly if that worker's bounded queue is saturated.
func (r *Router) Enqueue(ev irc.IncomingEvent) bool {
	if !strings.HasPrefix(strings.TrimSpace(ev.Text), r.cfg.CommandPrefix) {
		return false
	}
	key := ev.Nick
	if ev.Account != "" && ev.Account != "*" {
		key = ev.Account
	}
	idx := fnv1aLower(key) % uint64(len(r.workerChs))
	select {
	case r.workerChs[idx] <- ev:
		return true
	default:
		r.droppedQueue.Add(1)
		return false
	}
}

// ProcessDirect executes an event synchronously (useful in unit tests and benchmarks).
func (r *Router) ProcessDirect(ev irc.IncomingEvent) {
	r.handleEvent(ev)
}

// Stats returns a snapshot of router telemetry.
func (r *Router) Stats() RouterStats {
	return RouterStats{
		Processed:     r.processed.Load(),
		DroppedQueue:  r.droppedQueue.Load(),
		RateLimited:   r.rateLimited.Load(),
		FloodIgnored:  r.floodIgnored.Load(),
		UnauthBlocked: r.unauthBlocked.Load(),
	}
}

// AnnounceMilestone posts a milestone to MilestoneChannel at most once per 10 seconds.
func (r *Router) AnnounceMilestone(text string) {
	if !r.cfg.AnnounceMilestones || r.cfg.MilestoneChannel == "" || r.sender == nil || text == "" {
		return
	}
	now := time.Now()
	r.msMu.Lock()
	if now.Sub(r.lastMS) < 10*time.Second {
		r.msMu.Unlock()
		return
	}
	r.lastMS = now
	r.msMu.Unlock()

	_ = r.sender.SendReply("PRIVMSG", r.cfg.MilestoneChannel, "[Milestone] "+text, false)
}

// allowUser applies per-user token bucket rate limiting plus temporary flood-ignore.
// Authenticated account keys and unauthenticated nick keys live in isolated namespaces.
// Returns (allowed, sendWarning).
func (r *Router) allowUser(key rateLimitKey, now time.Time) (bool, bool) {
	r.rlMu.Lock()
	defer r.rlMu.Unlock()

	b, ok := r.buckets[key]
	if !ok {
		if len(r.buckets) >= r.maxBuckets {
			// Sweep expired buckets before rejecting new unauthenticated nicks.
			r.cleanupBucketsLocked(now)
			if len(r.buckets) >= r.maxBuckets && !key.isAccount {
				r.rateLimited.Add(1)
				return false, false
			}
		}
		b = &userBucket{
			tokens:     float64(r.cfg.PerUserBurst),
			lastRefill: now,
		}
		r.buckets[key] = b
	}

	if now.Before(b.ignoreUntil) {
		r.floodIgnored.Add(1)
		return false, false
	}

	dt := now.Sub(b.lastRefill).Seconds()
	if dt > 0 {
		b.tokens += dt * r.cfg.PerUserRatePerSec
		burst := float64(r.cfg.PerUserBurst)
		if b.tokens > burst {
			b.tokens = burst
		}
		b.lastRefill = now
	}

	if b.tokens >= 1.0 {
		b.tokens -= 1.0
		return true, false
	}

	r.rateLimited.Add(1)
	if now.Sub(b.rejectStart) > 10*time.Second {
		b.rejectStart = now
		b.rejects = 1
		return false, true
	}
	b.rejects++
	if b.rejects >= 10 {
		b.ignoreUntil = now.Add(30 * time.Second)
		b.rejects = 0
		r.floodIgnored.Add(1)
		return false, false
	}
	return false, false
}

func (r *Router) cleanupBuckets(now time.Time) {
	r.rlMu.Lock()
	r.cleanupBucketsLocked(now)
	r.rlMu.Unlock()
}

func (r *Router) cleanupBucketsLocked(now time.Time) {
	for k, b := range r.buckets {
		if now.Sub(b.lastRefill) > 5*time.Minute && now.After(b.ignoreUntil) {
			delete(r.buckets, k)
		}
	}
}

func (r *Router) resolveAccount(ev irc.IncomingEvent) (string, bool) {
	if r.cfg.AuthMode == "nick" {
		if ev.Account != "" {
			return asciiLowerIfNeeded(ev.Account), true
		}
		if ev.Nick != "" {
			return asciiLowerIfNeeded(ev.Nick), true
		}
		return "", false
	}
	// Strict "account" mode requires verified IRCv3/NickServ account.
	if ev.Account == "" || ev.Account == "*" {
		return "", false
	}
	return asciiLowerIfNeeded(ev.Account), true
}

func (r *Router) isAdmin(account string) bool {
	_, ok := r.admins[asciiLowerIfNeeded(account)]
	return ok
}

func (r *Router) reply(ev irc.IncomingEvent, text string) {
	r.replyWithPrefs(ev, text, false)
}

func (r *Router) replyWithPrefs(ev irc.IncomingEvent, text string, preferChannel bool) {
	if r.sender == nil || text == "" {
		return
	}
	cmd := "NOTICE"
	target := ev.Nick
	if ev.IsPM {
		cmd = "PRIVMSG"
		target = ev.Nick
	} else if preferChannel {
		cmd = "PRIVMSG"
		target = ev.Target
	} else {
		switch r.cfg.ReplyMode {
		case "channel":
			cmd = "PRIVMSG"
			target = ev.Target
		case "privmsg":
			cmd = "PRIVMSG"
			target = ev.Nick
		default:
			cmd = "NOTICE"
			target = ev.Nick
		}
	}
	_ = r.sender.SendReply(cmd, target, text, false)
}
