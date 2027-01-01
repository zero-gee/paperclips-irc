package game

import (
	"math"
	"strings"
	"testing"
)

func TestStage1ToStage3AndPrestige(t *testing.T) {
	p := NewPlayer("alice", "Alice", 1000)

	// Stage 1: manual clip, price, wire, autoclipper.
	if _, err := ActionClip(p, 50); err != nil {
		t.Fatal(err)
	}
	if p.Clips != 50 || p.Wire != 950 {
		t.Fatalf("expected 50 clips / 950 wire, got %.0f / %.0f", p.Clips, p.Wire)
	}
	if _, err := ActionSetPrice(p, 0.10); err != nil {
		t.Fatal(err)
	}
	Advance(p, 1020)
	if p.Funds <= 0 {
		t.Fatalf("expected clip sales to generate funds, got %.2f", p.Funds)
	}
	if p.Wire < 950 {
		t.Fatal("unexpected wire change with 0 autocliPPers")
	}

	p.Funds = 1e9
	msg, err := ActionBuy(p, "ac", 10, false)
	if err != nil || !strings.Contains(msg, "Bought 10 AC") {
		t.Fatalf("expected bulk AC buy, got %q err=%v", msg, err)
	}

	// Verify O(1) geometric bulk buy never exceeds budget.
	prevFunds := p.Funds
	qty, cost := ComputeGeometricBulk(prevFunds, 1.0, 1.1, float64(p.AutoClippers), 100000)
	if qty <= 0 || cost > prevFunds {
		t.Fatalf("invalid bulk result: qty=%d cost=%.2f budget=%.2f", qty, cost, prevFunds)
	}

	// Project flow into Stage 2 (Earth).
	p.SetProject(ProjBitCEV)
	p.Ops = 100000
	_, ms, err := ActionBuyProject(p, "hypnodrones")
	if err != nil {
		t.Fatal(err)
	}
	if p.Stage != StageEarth || ms == "" {
		t.Fatalf("expected Stage 2 transition with milestone, got stage=%d ms=%q", p.Stage, ms)
	}
	Advance(p, 1120)
	if p.Clips <= 1e6 {
		t.Fatalf("expected Stage 2 drones/factories to progress beyond starter wire: avail=%.0f acq=%.0f clips=%.0f", p.AvailableMatter, p.AcquiredMatter, p.Clips)
	}

	// Verify power-starved soft-lock protection (eff floor 0.05).
	p.SolarFarms = 0
	p.StoredPower = 0
	p.Wire = 1e12
	clipsBefore := p.Clips
	Advance(p, 1130)
	if p.Clips <= clipsBefore {
		t.Fatal("expected 0.05 efficiency floor to prevent power soft-lock")
	}

	// Stage 2 -> Stage 3 (Space).
	p.SetProject(ProjBitHyperspeedFac)
	p.Clips = 1e14
	p.Ops = 200000
	p.StoredPower = 20000
	if _, _, err := ActionBuyProject(p, "space_exp"); err != nil {
		t.Fatal(err)
	}
	if p.Stage != StageSpace {
		t.Fatalf("expected Stage 3, got %d", p.Stage)
	}
	p.ProbesActive = 1e9
	p.PD_Speed = 5
	p.PD_Explore = 5
	p.PD_Rep = 5
	p.PD_Haz = 5
	Advance(p, 20000)
	if p.Stage != StageComplete && p.ExploredPct <= 0 {
		t.Fatalf("expected space exploration progress, got pct=%.4f stage=%d", p.ExploredPct, p.Stage)
	}

	// Complete & Prestige.
	p.Stage = StageComplete
	p.ExploredPct = 100
	_, pms, err := ActionPrestige(p, 20001)
	if err != nil {
		t.Fatal(err)
	}
	if p.Universe != 2 || p.Stage != StageBusiness || pms == "" {
		t.Fatalf("unexpected prestige state: uni=%d stage=%d", p.Universe, p.Stage)
	}
}

func TestStrategyTournamentAndSanitization(t *testing.T) {
	p := NewPlayer("bob", "Bob", 500)
	p.UnlockedStrategies = (1 << NumStrategies) - 1
	p.ActiveStrategy = StratTitForTat
	earned, summary := RunTournament(p, 500)
	if earned <= 0 || !strings.Contains(summary, "Tourney done!") {
		t.Fatalf("unexpected tournament result: earned=%.2f summary=%q", earned, summary)
	}

	// Inject NaN / Inf / negative values; sanitizer must repair cleanly.
	p.Clips = math.NaN()
	p.Funds = math.Inf(1)
	p.Wire = -500
	p.Price = -10
	p.Ops = 1e99
	SanitizePlayer(p)
	if math.IsNaN(p.Clips) || math.IsInf(p.Funds, 0) || p.Wire != 0 || p.Price < 0.01 || p.Ops > p.MaxOps() {
		t.Fatalf("SanitizePlayer failed to clamp bad values: %+v", p)
	}
}

func TestFormatNumAndStatusLength(t *testing.T) {
	cases := []struct {
		v    float64
		want string
	}{
		{0, "0"},
		{42, "42"},
		{1500, "1.50K"},
		{1234567, "1.23M"},
		{1e12, "1.00T"},
		{1e40, "1.00e+40"},
		{math.NaN(), "0"},
	}
	for _, tc := range cases {
		if got := FormatNum(tc.v); got != tc.want {
			t.Errorf("FormatNum(%v) = %q, want %q", tc.v, got, tc.want)
		}
	}

	p := NewPlayer("charlie", "Charlie", 100)
	for _, stg := range []uint8{StageBusiness, StageEarth, StageSpace, StageComplete} {
		p.Stage = stg
		status := FormatStatus(p)
		if len(status) > 360 {
			t.Errorf("Stage %d status too long for IRC (%d bytes): %s", stg, len(status), status)
		}
	}
}

func TestFloatToInt64OverflowRegression(t *testing.T) {
	p := NewPlayer("whale", "Whale", 1000)
	p.Funds = 1e30
	p.WirePrice = 10

	msg, err := ActionBuyWire(p, true, 0)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(msg, "Bought 1000000 spool") || p.Wire <= 1000 {
		t.Fatalf("unexpected bulk wire buy at 1e30 funds: %q wire=%.0f", msg, p.Wire)
	}

	qty, cost := ComputeGeometricBulk(1e30, 1.0, 1.02, 0, MaxBulkBuy)
	if qty <= 0 || qty > MaxBulkBuy || cost > 1e30 || math.IsNaN(cost) {
		t.Fatalf("ComputeGeometricBulk overflowed: qty=%d cost=%v", qty, cost)
	}

	p.Stage = StageSpace
	p.Clips = 1e40
	p.ProbesActive = 100
	lmsg, err := ActionLaunchProbes(p, MaxProbeLaunch)
	if err != nil || !strings.Contains(lmsg, "Launched 1000000 probe") {
		t.Fatalf("unexpected bulk probe launch: %q err=%v", lmsg, err)
	}
}

func TestStage1TrustProgressionToHypnodrones(t *testing.T) {
	p := NewPlayer("trusty", "Trusty", 1000)
	p.SetProject(ProjBitStratMod)
	p.SetProject(ProjBitCEV)
	p.Memory = 100
	p.Ops = 100000
	p.Yomi = 10000

	for _, id := range []string{"cancer", "peace", "warming", "baldness"} {
		p.Ops = 100000
		if _, _, err := ActionBuyProject(p, id); err != nil {
			t.Fatalf("failed buying %s: %v", id, err)
		}
	}
	if p.Trust < 59 {
		t.Fatalf("expected >=59 Trust after philanthropic chain, got %d", p.Trust)
	}
	// Allocate Trust to Memory and verify HypnoDrones is affordable.
	p.Memory = 70
	p.Ops = 70000
	if _, _, err := ActionBuyProject(p, "hypnodrones"); err != nil {
		t.Fatal(err)
	}
	if p.Stage != StageEarth || p.MatterConsumed != 0 || p.AvailableMatter != EarthInitialMatter {
		t.Fatalf("unexpected Stage 2 transition state: stage=%d consumed=%.0f avail=%.0f", p.Stage, p.MatterConsumed, p.AvailableMatter)
	}
}

func TestStage2MatterPrecisionDepletion(t *testing.T) {
	p := NewPlayer("miner", "Miner", 1000)
	p.Stage = StageEarth
	p.AvailableMatter = EarthInitialMatter
	p.MatterConsumed = 0
	p.HarvesterDrones = 1
	p.WireDrones = 1
	p.Factories = 1
	p.SolarFarms = 10
	p.BatteryTowers = 5
	p.StoredPower = 10000

	Advance(p, 1100)
	if p.MatterConsumed <= 0 {
		t.Fatalf("expected MatterConsumed > 0, got %v", p.MatterConsumed)
	}
	if p.AvailableMatter >= EarthInitialMatter {
		t.Fatalf("expected AvailableMatter to decrease cleanly from EarthInitialMatter: avail=%v consumed=%v", p.AvailableMatter, p.MatterConsumed)
	}

	// Drive to full Earth depletion.
	p.MatterConsumed = EarthInitialMatter - 1000
	p.AvailableMatter = 1000
	Advance(p, 1110)
	if p.AvailableMatter != 0 || p.MatterConsumed != EarthInitialMatter {
		t.Fatalf("expected full depletion (avail=0, consumed=EarthInitialMatter), got avail=%v consumed=%v", p.AvailableMatter, p.MatterConsumed)
	}
}

func TestFormatStatusWorstCaseLength(t *testing.T) {
	p := NewPlayer("extreme", "ExtremeNick", 100)
	p.Clips = 1e119
	p.UnusedClips = 1e118
	p.TotalClips = 1e119
	p.LastCPS = 1e115
	p.Funds = 1e119
	p.Wire = 1e119
	p.AutoClippers = 999999999
	p.MegaClippers = 999999999
	p.MarketingLevel = 9999
	p.Trust = 9999
	p.Processors = 9999
	p.Memory = 9999
	p.Ops = 9999000
	p.Creativity = 1e119
	p.Yomi = 1e119
	p.SetProject(ProjBitWireBuyer)
	p.SetProject(ProjBitMegaClip)
	p.SetProject(ProjBitCreativity)
	p.SetProject(ProjBitStratMod)
	p.SetProject(ProjBitSwarm)
	p.AvailableMatter = EarthInitialMatter
	p.AcquiredMatter = 1e119
	p.HarvesterDrones = 1e119
	p.WireDrones = 1e119
	p.Factories = 1e119
	p.SolarFarms = 1e119
	p.BatteryTowers = 1e119
	p.StoredPower = 1e119
	p.SwarmGifts = 9999
	p.ProbesActive = 1e40
	p.Drifters = 1e40
	p.Honor = 1e119
	p.Universe = 9999

	for _, stg := range []uint8{StageBusiness, StageEarth, StageSpace, StageComplete} {
		p.Stage = stg
		s := FormatStatus(p)
		if len(s) == 0 || len(s) > 384 {
			t.Errorf("Stage %d worst-case status length out of bounds (%d bytes): %s", stg, len(s), s)
		}
		if strings.ContainsAny(s, "\r\n\x00") {
			t.Errorf("Stage %d status contains unsafe control char: %q", stg, s)
		}
	}
}

