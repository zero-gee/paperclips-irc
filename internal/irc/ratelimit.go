package irc

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	controlQueueSize  = 256
	maxQueuedPerUser  = 4
	floodExemptRate   = 1000.0
	floodExemptBurst  = 256
)

// OutboundStats exposes lock-free queue telemetry.
type OutboundStats struct {
	Sent      int64
	Dropped   int64
	Coalesced int64
}

// OutboundQueue provides priority control sending (PONG, PING, CAP, SASL, JOIN, etc.)
// and fair round-robin per-recipient queueing with token-bucket pacing.
type OutboundQueue struct {
	ctrlCh chan string

	mu         sync.Mutex
	maxQueued  int
	totalQueue int
	buckets    map[string]*recipientBucket
	order      []string
	head       int

	rate        float64
	burst       float64
	tokens      float64
	lastRefill  time.Time
	floodExempt bool

	notifyCh chan struct{}

	sent      atomic.Int64
	dropped   atomic.Int64
	coalesced atomic.Int64
}

type recipientBucket struct {
	lines  [maxQueuedPerUser]string
	start  int
	count  int
	inRing bool
}

// NewOutboundQueue constructs a new prioritized, fair outbound IRC queue.
func NewOutboundQueue(maxQueued int, ratePerSec float64, burst int, floodExempt bool) *OutboundQueue {
	if maxQueued < 16 {
		maxQueued = 16
	}
	if floodExempt {
		if ratePerSec < floodExemptRate {
			ratePerSec = floodExemptRate
		}
		if burst < floodExemptBurst {
			burst = floodExemptBurst
		}
	} else {
		if ratePerSec <= 0 {
			ratePerSec = 0.8
		}
		if burst < 1 {
			burst = 4
		}
	}
	return &OutboundQueue{
		ctrlCh:      make(chan string, controlQueueSize),
		maxQueued:   maxQueued,
		buckets:     make(map[string]*recipientBucket, 256),
		order:       make([]string, 0, 256),
		rate:        ratePerSec,
		burst:       float64(burst),
		tokens:      float64(burst),
		lastRefill:  time.Now(),
		floodExempt: floodExempt,
		notifyCh:    make(chan struct{}, 1),
	}
}

// EnqueueControl pushes a high-priority protocol line (PONG, CAP, AUTHENTICATE, etc.).
// Never blocks indefinitely; drops if the control buffer is saturated.
func (q *OutboundQueue) EnqueueControl(line string) bool {
	select {
	case q.ctrlCh <- line:
		q.signal()
		return true
	default:
		q.dropped.Add(1)
		return false
	}
}

// EnqueueFair pushes a rate-limited user/channel reply into that recipient's fair slot.
// Each recipient holds at most 2 pending lines; newer lines replace the oldest pending line
// so active players get their latest state and no single user can starve others.
func asciiLowerIfNeeded(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return strings.ToLower(s)
		}
	}
	return s
}

func (q *OutboundQueue) EnqueueFair(target, line string) bool {
	key := asciiLowerIfNeeded(target)

	q.mu.Lock()
	b, ok := q.buckets[key]
	if !ok {
		if q.totalQueue >= q.maxQueued {
			q.mu.Unlock()
			q.dropped.Add(1)
			return false
		}
		b = &recipientBucket{}
		q.buckets[key] = b
	}

	if b.count == maxQueuedPerUser {
		// Replace oldest pending message for this recipient (coalescing).
		b.lines[b.start] = line
		b.start = (b.start + 1) % maxQueuedPerUser
		q.coalesced.Add(1)
	} else {
		if q.totalQueue >= q.maxQueued {
			q.mu.Unlock()
			q.dropped.Add(1)
			return false
		}
		idx := (b.start + b.count) % maxQueuedPerUser
		b.lines[idx] = line
		b.count++
		q.totalQueue++
	}

	if !b.inRing {
		b.inRing = true
		q.order = append(q.order, key)
	}
	q.mu.Unlock()

	q.signal()
	return true
}

// Dequeue waits until either a priority control line is ready or a fair line is allowed
// by the token bucket pacer, returning (line, isControl, ok).
func (q *OutboundQueue) Dequeue(ctx context.Context) (string, bool, bool) {
	for {
		// Always prioritize control traffic immediately.
		select {
		case line := <-q.ctrlCh:
			q.sent.Add(1)
			return line, true, true
		default:
		}

		// Try to dequeue a fair message if tokens allow.
		line, ok, wait := q.tryDequeueFair(time.Now())
		if ok {
			q.sent.Add(1)
			return line, false, true
		}

		if wait > 0 {
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return "", false, false
			case line := <-q.ctrlCh:
				timer.Stop()
				q.sent.Add(1)
				return line, true, true
			case <-timer.C:
			}
			continue
		}

		// Queue is empty; wait for new data or cancellation.
		select {
		case <-ctx.Done():
			return "", false, false
		case line := <-q.ctrlCh:
			q.sent.Add(1)
			return line, true, true
		case <-q.notifyCh:
		}
	}
}

func (q *OutboundQueue) tryDequeueFair(now time.Time) (string, bool, time.Duration) {
	q.mu.Lock()
	defer q.mu.Unlock()

	if q.totalQueue == 0 {
		q.compactRingLocked()
		return "", false, 0
	}

	// Refill tokens.
	if dt := now.Sub(q.lastRefill).Seconds(); dt > 0 {
		q.tokens += dt * q.rate
		if q.tokens > q.burst {
			q.tokens = q.burst
		}
		q.lastRefill = now
	}

	if q.tokens < 1.0 {
		deficit := 1.0 - q.tokens
		wait := time.Duration((deficit / q.rate) * float64(time.Second))
		if wait < time.Millisecond {
			wait = time.Millisecond
		}
		return "", false, wait
	}

	// Round-robin pick the next non-empty recipient bucket.
	for q.head < len(q.order) {
		key := q.order[q.head]
		q.order[q.head] = ""
		q.head++

		b, ok := q.buckets[key]
		if !ok || b.count == 0 {
			delete(q.buckets, key)
			continue
		}

		line := b.lines[b.start]
		b.lines[b.start] = ""
		b.start = (b.start + 1) % maxQueuedPerUser
		b.count--
		q.totalQueue--
		q.tokens -= 1.0

		if b.count > 0 {
			q.order = append(q.order, key)
		} else {
			b.inRing = false
			delete(q.buckets, key)
		}

		if q.head > 256 && q.head*2 >= len(q.order) {
			q.compactRingLocked()
		}
		return line, true, 0
	}

	q.compactRingLocked()
	return "", false, 0
}

func (q *OutboundQueue) compactRingLocked() {
	if q.head == 0 {
		return
	}
	rem := len(q.order) - q.head
	if rem <= 0 {
		q.order = q.order[:0]
		q.head = 0
		return
	}
	copy(q.order, q.order[q.head:])
	q.order = q.order[:rem]
	q.head = 0
}

func (q *OutboundQueue) signal() {
	select {
	case q.notifyCh <- struct{}{}:
	default:
	}
}

// ResetControl drops any stale control lines from a previous connection.
func (q *OutboundQueue) ResetControl() {
	for {
		select {
		case <-q.ctrlCh:
		default:
			return
		}
	}
}

// Stats returns a snapshot of outbound queue metrics.
func (q *OutboundQueue) Stats() OutboundStats {
	return OutboundStats{
		Sent:      q.sent.Load(),
		Dropped:   q.dropped.Load(),
		Coalesced: q.coalesced.Load(),
	}
}

// Pending returns the number of queued fair messages.
func (q *OutboundQueue) Pending() int {
	q.mu.Lock()
	n := q.totalQueue
	q.mu.Unlock()
	return n
}
