package store

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"paperclips-irc/internal/game"
)

func TestShardedStoreConcurrencyAndCapacity(t *testing.T) {
	st := NewShardedStore(100)
	var wg sync.WaitGroup
	for i := 0; i < 150; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			acc := fmt.Sprintf("user%d", id)
			_, _, _, _ = st.WithPlayer(acc, acc, 1000, true, func(p *game.Player) (string, string, error) {
				p.Clips += float64(id)
				p.TotalClips += float64(id)
				return "ok", "", nil
			})
		}(i)
	}
	wg.Wait()

	if got := st.PlayerCount(); got != 100 {
		t.Fatalf("expected strict capacity cap of 100, got %d", got)
	}

	snap := st.RefreshLeaderboard(1001, 900)
	if snap.PlayerCount != 100 || len(snap.Top) != 10 {
		t.Fatalf("unexpected leaderboard snapshot: count=%d top=%d", snap.PlayerCount, len(snap.Top))
	}
}

func TestPersistSaveLoadAndBackupRecovery(t *testing.T) {
	dir := t.TempDir()
	st := NewShardedStore(500)
	for i := 0; i < 25; i++ {
		acc := fmt.Sprintf("acc%d", i)
		p := game.NewPlayer(acc, "Nick"+acc, 1000)
		p.Clips = float64(i * 100)
		p.TotalClips = p.Clips
		if err := st.SeedPlayer(p); err != nil {
			t.Fatal(err)
		}
	}
	st.Ban("badactor")

	// Save twice so backup file exists.
	if err := st.Save(dir); err != nil {
		t.Fatalf("Save 1: %v", err)
	}
	if err := st.Save(dir); err != nil {
		t.Fatalf("Save 2: %v", err)
	}

	st2 := NewShardedStore(500)
	n, usedBak, err := st2.Load(dir)
	if err != nil || usedBak || n != 25 {
		t.Fatalf("Load primary: n=%d bak=%t err=%v", n, usedBak, err)
	}
	if !st2.IsBanned("badactor") {
		t.Fatal("expected ban list to persist")
	}

	// Corrupt primary file and ensure backup recovery succeeds.
	primaryPath := filepath.Join(dir, primaryFile)
	if err := os.WriteFile(primaryPath, []byte("PCLP\x00\x00\x00\x01corrupt!"), 0o600); err != nil {
		t.Fatal(err)
	}
	st3 := NewShardedStore(500)
	n, usedBak, err = st3.Load(dir)
	if err != nil || !usedBak || n != 25 {
		t.Fatalf("expected backup recovery of 25 players, got n=%d bak=%t err=%v", n, usedBak, err)
	}
}
