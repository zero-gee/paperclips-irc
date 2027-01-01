package bot

import (
	"runtime"
	"strconv"
	"testing"
	"time"

	"paperclips-irc/internal/config"
	"paperclips-irc/internal/game"
	"paperclips-irc/internal/irc"
	"paperclips-irc/internal/store"
)

func seed5000(tb testing.TB, now int64) *store.ShardedStore {
	tb.Helper()
	st := store.NewShardedStore(5000)
	for i := 0; i < 5000; i++ {
		acc := "p" + strconv.Itoa(i)
		p := game.NewPlayer(acc, "Nick"+strconv.Itoa(i), now-5)
		p.LastActive = now - 5
		switch i % 3 {
		case 0: // Stage 1
			p.AutoClippers = int64(5 + i%40)
			p.Wire = 50000
			p.Funds = 2500
			p.MarketingLevel = 2
			p.SetProject(game.ProjBitCreativity)
		case 1: // Stage 2
			p.Stage = game.StageEarth
			p.AvailableMatter = game.EarthInitialMatter * 0.8
			p.AcquiredMatter = 1e15
			p.Wire = 1e15
			p.HarvesterDrones = 50
			p.WireDrones = 50
			p.Factories = 5
			p.SolarFarms = 50
			p.BatteryTowers = 5
			p.StoredPower = 40000
			p.SetProject(game.ProjBitSwarm)
		case 2: // Stage 3
			p.Stage = game.StageSpace
			p.ProbesActive = 1e6 + float64(i)*1000
			p.Drifters = 50000
			p.ProbeTrust = 20
			p.PD_Speed = 3
			p.PD_Explore = 3
			p.PD_Rep = 6
			p.PD_Haz = 4
			p.PD_Fac = 1
			p.PD_Harv = 1
			p.PD_Wire = 1
			p.PD_Combat = 1
			p.ExploredPct = float64(i%90) + 0.5
		}
		if err := st.SeedPlayer(p); err != nil {
			tb.Fatal(err)
		}
	}
	return st
}

func BenchmarkTick5000Players(b *testing.B) {
	now := int64(1700000000)
	st := seed5000(b, now)
	activeSince := now - 600
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		t := now + int64((i+1)*5)
		st.TickActiveWindow(t, activeSince)
	}
}

func BenchmarkLeaderboard5000(b *testing.B) {
	now := int64(1700000000)
	st := seed5000(b, now)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		st.RefreshLeaderboard(now, now-600)
	}
}

func BenchmarkCommandBurst5000(b *testing.B) {
	now := int64(1700000000)
	st := seed5000(b, now)
	cfg := config.Default()
	cfg.ServerHost = "irc.bench"
	cfg.PerUserBurst = 100000
	cfg.PerUserRatePerSec = 100000
	cfg.Normalize()
	r := NewRouter(cfg, st, &captureSender{}, nil)

	events := make([]irc.IncomingEvent, 5000)
	for i := 0; i < 5000; i++ {
		acc := "p" + strconv.Itoa(i)
		cmd := "!status"
		if i%3 == 0 {
			cmd = "!clip 1"
		}
		events[i] = irc.IncomingEvent{
			Target:  "#paperclips",
			Nick:    "Nick" + strconv.Itoa(i),
			Account: acc,
			Text:    cmd,
			Time:    time.Unix(now+5, 0),
		}
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		ev := events[i%5000]
		r.ProcessDirect(ev)
	}
}

func BenchmarkSnapshotSave5000(b *testing.B) {
	now := int64(1700000000)
	st := seed5000(b, now)
	dir := b.TempDir()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := st.Save(dir); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkParseMessageTagged(b *testing.B) {
	line := "@account=alice;time=2026-01-01T00:00:00.000Z :Alice!~alice@user.irc PRIVMSG #paperclips :!buy ac max\r\n"
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := irc.ParseMessage(line); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkFormatStatus(b *testing.B) {
	p := game.NewPlayer("alice", "Alice", 1000)
	p.AutoClippers = 42
	p.Funds = 12345.67
	p.Clips = 987654
	p.SetProject(game.ProjBitCreativity)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = game.FormatStatus(p)
	}
}

func TestMemoryFootprint5000Players(t *testing.T) {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)

	st := seed5000(t, 1700000000)
	st.RefreshLeaderboard(1700000000, 1699999400)
	runtime.GC()
	runtime.ReadMemStats(&after)

	var diff uint64
	if after.HeapAlloc > before.HeapAlloc {
		diff = after.HeapAlloc - before.HeapAlloc
	}
	t.Logf("5,000 players heap delta: %.2f MB (%.0f bytes/player)", float64(diff)/(1024*1024), float64(diff)/5000.0)
	t.Logf("Total live heap: %.2f MB", float64(after.HeapAlloc)/(1024*1024))
	runtime.KeepAlive(st)
}
