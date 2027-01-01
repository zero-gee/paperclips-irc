package store

import (
	"cmp"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"

	"paperclips-irc/internal/game"
)

const NumShards = 64

var (
	ErrCapacityReached = errors.New("maximum player capacity reached")
	ErrPlayerNotFound  = errors.New("player not found; use !start first")
	ErrPlayerBanned    = errors.New("account is banned from this game")
)

type playerShard struct {
	mu      sync.RWMutex
	players map[string]*game.Player
}

// LeaderboardEntry is a compact copy used in lock-free leaderboard snapshots.
type LeaderboardEntry struct {
	Account  string
	Nick     string
	Stage    uint8
	Universe int32
	Clips    float64
	Total    float64
}

// LeaderboardSnapshot is an immutable snapshot swapped atomically.
type LeaderboardSnapshot struct {
	UpdatedAt        int64
	TotalGlobalClips float64
	PlayerCount      int
	ActiveCount      int
	Top              []LeaderboardEntry
	Ranks            map[string]int
}

// ShardedStore stores up to MaxPlayers safely across 64 independently locked shards.
// It never exposes raw unlocked *game.Player pointers.
type ShardedStore struct {
	shards     [NumShards]playerShard
	maxPlayers int

	count     atomic.Int64
	lb        atomic.Pointer[LeaderboardSnapshot]
	lbMu      sync.Mutex
	lbScratch []LeaderboardEntry
	saveMu    sync.Mutex
	snapBuf   []game.Player
	banMu    sync.RWMutex
	banned   map[string]struct{}
	dirtyGen atomic.Uint64
	savedGen atomic.Uint64
}

// NewShardedStore initializes a 64-shard player store.
func NewShardedStore(maxPlayers int) *ShardedStore {
	if maxPlayers < 1 {
		maxPlayers = 5000
	}
	s := &ShardedStore{
		maxPlayers: maxPlayers,
		banned:     make(map[string]struct{}),
	}
	perShardCap := (maxPlayers / NumShards) + 8
	for i := range s.shards {
		s.shards[i].players = make(map[string]*game.Player, perShardCap)
	}
	empty := &LeaderboardSnapshot{Ranks: make(map[string]int)}
	s.lb.Store(empty)
	return s
}

func shardIndex(key string) uint64 {
	// FNV-1a 64-bit hash over lowercase account key.
	const offset64 = 14695981039346656037
	const prime64 = 1099511628211
	h := uint64(offset64)
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		h ^= uint64(c)
		h *= prime64
	}
	return h & (NumShards - 1)
}

func normAccount(account string) string {
	for i := 0; i < len(account); i++ {
		if account[i] >= 'A' && account[i] <= 'Z' {
			return strings.ToLower(account)
		}
	}
	return account
}

// PlayerCount returns the current number of registered players.
func (s *ShardedStore) PlayerCount() int {
	return int(s.count.Load())
}

// MarkClean syncs savedGen to the current dirtyGen after a successful save/load.
func (s *ShardedStore) MarkClean() {
	s.savedGen.Store(s.dirtyGen.Load())
}

// IsDirty reports whether state has been modified since the last save.
func (s *ShardedStore) IsDirty() bool {
	return s.dirtyGen.Load() != s.savedGen.Load()
}

func (s *ShardedStore) markDirty() {
	s.dirtyGen.Add(1)
}

// Ban prevents an account from playing.
func (s *ShardedStore) Ban(account string) {
	key := normAccount(account)
	s.banMu.Lock()
	s.banned[key] = struct{}{}
	s.banMu.Unlock()
	s.markDirty()
}

// Unban lifts a ban on an account.
func (s *ShardedStore) Unban(account string) {
	key := normAccount(account)
	s.banMu.Lock()
	delete(s.banned, key)
	s.banMu.Unlock()
	s.markDirty()
}

// IsBanned reports whether an account is currently banned.
func (s *ShardedStore) IsBanned(account string) bool {
	key := normAccount(account)
	s.banMu.RLock()
	_, ok := s.banned[key]
	s.banMu.RUnlock()
	return ok
}

// BannedList returns a copy of all banned accounts.
func (s *ShardedStore) BannedList() []string {
	s.banMu.RLock()
	out := make([]string, 0, len(s.banned))
	for k := range s.banned {
		out = append(out, k)
	}
	s.banMu.RUnlock()
	slices.Sort(out)
	return out
}

// WithPlayer locks only the player's shard, advances the simulation to nowUnix,
// executes fn transactionally, and returns its output.
func (s *ShardedStore) WithPlayer(
	account, nick string,
	nowUnix int64,
	createIfMissing bool,
	fn func(p *game.Player) (reply string, milestone string, err error),
) (reply string, milestones []string, created bool, err error) {
	key := normAccount(account)
	if s.IsBanned(key) {
		return "", nil, false, ErrPlayerBanned
	}

	sh := &s.shards[shardIndex(key)]
	sh.mu.Lock()
	p, ok := sh.players[key]
	if !ok {
		if !createIfMissing {
			sh.mu.Unlock()
			return "", nil, false, ErrPlayerNotFound
		}
		if int(s.count.Load()) >= s.maxPlayers {
			sh.mu.Unlock()
			return "", nil, false, ErrCapacityReached
		}
		// Double-check under atomic increment to guarantee cap strictly.
		if int(s.count.Add(1)) > s.maxPlayers {
			s.count.Add(-1)
			sh.mu.Unlock()
			return "", nil, false, ErrCapacityReached
		}
		p = game.NewPlayer(key, nick, nowUnix)
		sh.players[key] = p
		created = true
	} else {
		if nick != "" && p.Nick != nick {
			p.Nick = nick
		}
		milestones = game.Advance(p, nowUnix)
	}
	p.LastActive = nowUnix

	var actionMilestone string
	if fn != nil {
		reply, actionMilestone, err = fn(p)
		if actionMilestone != "" {
			milestones = append(milestones, actionMilestone)
		}
	}
	game.SanitizePlayer(p)
	sh.mu.Unlock()

	s.markDirty()
	return reply, milestones, created, err
}

// DeletePlayer removes a player from the store (admin reset).
func (s *ShardedStore) DeletePlayer(account string) bool {
	key := normAccount(account)
	sh := &s.shards[shardIndex(key)]
	sh.mu.Lock()
	_, ok := sh.players[key]
	if ok {
		delete(sh.players, key)
		s.count.Add(-1)
	}
	sh.mu.Unlock()
	if ok {
		s.markDirty()
	}
	return ok
}

// SeedPlayer inserts a sanitized player directly (used during load/benchmarks).
func (s *ShardedStore) SeedPlayer(p *game.Player) error {
	if p == nil || p.Account == "" {
		return errors.New("invalid player")
	}
	key := normAccount(p.Account)
	p.Account = key
	game.SanitizePlayer(p)

	sh := &s.shards[shardIndex(key)]
	sh.mu.Lock()
	_, exists := sh.players[key]
	if !exists {
		if int(s.count.Add(1)) > s.maxPlayers {
			s.count.Add(-1)
			sh.mu.Unlock()
			return ErrCapacityReached
		}
	}
	sh.players[key] = p
	sh.mu.Unlock()
	return nil
}

// TickActiveWindow advances players who were active at or after activeSince.
// Returns any milestones emitted during the tick (capped per call).
func (s *ShardedStore) TickActiveWindow(nowUnix int64, activeSince int64) (milestones []string) {
	const maxMilestonesPerTick = 8
	ticked := false
	for i := range s.shards {
		sh := &s.shards[i]
		sh.mu.Lock()
		for _, p := range sh.players {
			if p.LastActive >= activeSince && p.Stage != game.StageComplete {
				ticked = true
				ms := game.Advance(p, nowUnix)
				for _, m := range ms {
					if len(milestones) < maxMilestonesPerTick {
						milestones = append(milestones, m)
					}
				}
			}
		}
		sh.mu.Unlock()
	}
	if ticked {
		s.markDirty()
	}
	return milestones
}

// RefreshLeaderboard copies lightweight entries across shards, sorts outside locks,
// and atomically swaps the immutable LeaderboardSnapshot.
func (s *ShardedStore) RefreshLeaderboard(nowUnix int64, activeSince int64) *LeaderboardSnapshot {
	s.lbMu.Lock()
	defer s.lbMu.Unlock()

	est := s.PlayerCount()
	if cap(s.lbScratch) < est {
		s.lbScratch = make([]LeaderboardEntry, 0, est)
	}
	entries := s.lbScratch[:0]
	globalClips := 0.0
	active := 0

	for i := range s.shards {
		sh := &s.shards[i]
		sh.mu.RLock()
		for _, p := range sh.players {
			entries = append(entries, LeaderboardEntry{
				Account:  p.Account,
				Nick:     p.Nick,
				Stage:    p.Stage,
				Universe: p.Universe,
				Clips:    p.Clips,
				Total:    p.TotalClips,
			})
			globalClips += p.TotalClips
			if p.LastActive >= activeSince {
				active++
			}
		}
		sh.mu.RUnlock()
	}
	s.lbScratch = entries

	slices.SortFunc(entries, func(a, b LeaderboardEntry) int {
		if c := cmp.Compare(b.Universe, a.Universe); c != 0 {
			return c
		}
		if c := cmp.Compare(b.Stage, a.Stage); c != 0 {
			return c
		}
		if c := cmp.Compare(b.Total, a.Total); c != 0 {
			return c
		}
		return cmp.Compare(a.Account, b.Account)
	})

	ranks := make(map[string]int, len(entries))
	for i := range entries {
		ranks[entries[i].Account] = i + 1
	}

	topN := min(len(entries), 10)
	top := make([]LeaderboardEntry, topN)
	copy(top, entries[:topN])

	snap := &LeaderboardSnapshot{
		UpdatedAt:        nowUnix,
		TotalGlobalClips: globalClips,
		PlayerCount:      len(entries),
		ActiveCount:      active,
		Top:              top,
		Ranks:            ranks,
	}
	s.lb.Store(snap)
	return snap
}

// GetLeaderboard returns the latest immutable leaderboard snapshot in O(1) with no locks.
func (s *ShardedStore) GetLeaderboard() *LeaderboardSnapshot {
	return s.lb.Load()
}

// GetRank returns the player's rank from the latest snapshot.
func (s *ShardedStore) GetRank(account string) (rank int, total int, globalClips float64, ok bool) {
	snap := s.lb.Load()
	if snap == nil {
		return 0, 0, 0, false
	}
	r, found := snap.Ranks[normAccount(account)]
	return r, snap.PlayerCount, snap.TotalGlobalClips, found
}

// SnapshotPlayers returns deep value copies of all players in a contiguous slice.
func (s *ShardedStore) SnapshotPlayers() []game.Player {
	return s.snapshotPlayersInto(nil)
}

func (s *ShardedStore) snapshotPlayersInto(dst []game.Player) []game.Player {
	est := s.PlayerCount()
	if cap(dst) < est {
		dst = make([]game.Player, 0, est)
	}
	out := dst[:0]
	for i := range s.shards {
		sh := &s.shards[i]
		sh.mu.RLock()
		for _, p := range sh.players {
			out = append(out, *p)
		}
		sh.mu.RUnlock()
	}
	return out
}
