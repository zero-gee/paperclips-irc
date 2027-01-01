package game

import "math"

// Game stages matching Universal Paperclips progression.
const (
	StageBusiness uint8 = 1
	StageEarth    uint8 = 2
	StageSpace    uint8 = 3
	StageComplete uint8 = 4
)

// Preference bitflags stored in Player.Prefs.
const (
	PrefColor        uint8 = 1 << 0
	PrefReplyChannel uint8 = 1 << 1
)

// Strategy IDs for the Strategic Modeling Prisoner's Dilemma tournament.
const (
	StratRandom uint8 = iota
	StratA100
	StratB100
	StratGreedy
	StratGenerous
	StratMinimax
	StratTitForTat
	StratBeatLast
	NumStrategies
)

var StrategyNames = [NumStrategies]string{
	"RANDOM",
	"A100",
	"B100",
	"GREEDY",
	"GENEROUS",
	"MINIMAX",
	"TIT_FOR_TAT",
	"BEAT_LAST",
}

// Numeric safety bounds and canonical constants.
const (
	MaxSafeFloat          = 1e120
	MaxOfflineCatchupSec  = 86400
	EarthInitialMatter    = 6e18
	UniverseInitialMatter = 3e55
	WirePerClip           = 1.0
	MaxBulkBuy            = 1_000_000
	MaxProbeLaunch        = 1_000_000
)

// Player holds the entire simulation state for a single account.
// It contains NO maps and NO slices so 5,000 players stay tiny in memory
// and serialize rapidly without pointer chasing.
type Player struct {
	Account string `json:"acc"`
	Nick    string `json:"nick"`

	// Lifecycle
	Stage       uint8 `json:"stg"`
	Universe    int32 `json:"uni"`
	Prefs       uint8 `json:"prefs"`
	CreatedAt   int64 `json:"cat"`
	LastTick    int64 `json:"lt"`
	LastActive  int64 `json:"la"`
	CompletedAt int64 `json:"done,omitempty"`

	// Core Paperclip counters
	Clips       float64 `json:"clips"`
	UnusedClips float64 `json:"uclips"`
	TotalClips  float64 `json:"tclips"` // lifetime across prestiges (for leaderboard option)

	// Stage 1: Business
	Funds              float64 `json:"funds"`
	Price              float64 `json:"price"`
	Wire               float64 `json:"wire"`
	WireSupplyPerSpool float64 `json:"wspool"`
	WirePrice          float64 `json:"wprice"`
	WireBuyerOn        bool    `json:"wb_on"`
	WireBasePrice      float64 `json:"wbprice"`
	WirePhase          float64 `json:"wphase"`
	MarketingLevel     int64   `json:"mkt"`
	MarketingBonus     float64 `json:"mkt_b"`
	AutoClippers       int64   `json:"ac"`
	AutoClipperMult    float64 `json:"ac_m"`
	MegaClippers       int64   `json:"mc"`
	MegaClipperMult    float64 `json:"mc_m"`
	LastCPS            float64 `json:"cps"`
	DemandCache        float64 `json:"dem"`

	// Trust & Computational Resources
	Trust          int64   `json:"trust"`
	NextTrustClips float64 `json:"ntclips"`
	FibPrev        float64 `json:"fib_p"`
	FibCurr        float64 `json:"fib_c"`
	Processors     int64   `json:"proc"`
	Memory         int64   `json:"mem"`
	Ops            float64 `json:"ops"`
	Creativity     float64 `json:"creat"`
	CreatMult      float64 `json:"creat_m"`
	QCompChips     int64   `json:"qchips"`
	QCompPhase     float64 `json:"qphase"`
	QCompCooldown  int64   `json:"qcd"`

	// Investments
	InvestBank   float64 `json:"inv_bank"`
	InvestStocks float64 `json:"inv_stk"`
	InvestLevel  int64   `json:"inv_lvl"`
	InvestRisk   uint8   `json:"inv_risk"` // 0=low, 1=med, 2=high

	// Strategic Modeling
	Yomi               float64 `json:"yomi"`
	UnlockedStrategies uint16  `json:"strats"`
	ActiveStrategy     uint8   `json:"astrat"`
	TourneyCooldown    int64   `json:"tcd"`
	AutoTourneyOn      bool    `json:"at_on"`
	AutoTourneyTimer   int64   `json:"at_tmr"`

	// Stage 2: Earth Drones & Power
	AvailableMatter float64 `json:"amat"`
	MatterConsumed  float64 `json:"mcons"`
	AcquiredMatter  float64 `json:"qmat"`
	HarvesterDrones float64 `json:"hdrone"`
	WireDrones      float64 `json:"wdrone"`
	Factories       float64 `json:"fac"`
	FactoryMult     float64 `json:"fac_m"`
	DroneMult       float64 `json:"drn_m"`
	SolarFarms      float64 `json:"solar"`
	BatteryTowers   float64 `json:"batt"`
	StoredPower     float64 `json:"pwr"`
	SwarmSlider     float64 `json:"sw_sld"` // 0=all work, 1=all think
	SwarmGifts      int64   `json:"sw_gft"`
	SwarmGiftTimer  int64   `json:"sw_tmr"`
	MomentumBonus   float64 `json:"mom"`

	// Stage 3: Space Probes & Combat
	UnexploredMatter float64 `json:"umat"`
	ExploredPct      float64 `json:"epct"`
	ProbesLaunched   float64 `json:"pr_l"`
	ProbesActive     float64 `json:"pr_a"`
	ProbesLostHaz    float64 `json:"pr_lh"`
	ProbesLostDrift  float64 `json:"pr_ld"`
	ProbesLostComb   float64 `json:"pr_lc"`
	Drifters         float64 `json:"drift"`
	ProbeTrust       int64   `json:"pr_tr"`
	Honor            float64 `json:"honor"`
	BattlesWon       int64   `json:"bwin"`
	BattlesLost      int64   `json:"bloss"`
	CombatOODA       bool    `json:"ooda"`
	NameBattlesDone  bool    `json:"nbd"`

	// Probe Design (sum <= ProbeTrust)
	PD_Speed   int64 `json:"pd_s"`
	PD_Explore int64 `json:"pd_e"`
	PD_Rep     int64 `json:"pd_r"`
	PD_Haz     int64 `json:"pd_h"`
	PD_Fac     int64 `json:"pd_f"`
	PD_Harv    int64 `json:"pd_hv"`
	PD_Wire    int64 `json:"pd_w"`
	PD_Combat  int64 `json:"pd_c"`

	// Bitmask of completed projects (up to 64 projects).
	CompletedProjects uint64 `json:"proj"`

	// Fast deterministic per-player PRNG state (xorshift64*).
	RNGState uint64 `json:"rng"`

	// Ephemeral/derived counters for prestige
	Prestiges int32 `json:"prest"`
}

// NewPlayer creates a new Universal Paperclips player starting at Stage 1.
func NewPlayer(account, nick string, nowUnix int64) *Player {
	seed := uint64(nowUnix)*0x9e3779b97f4a7c15 + 1
	for i := 0; i < len(account); i++ {
		seed = seed*131 + uint64(account[i])
	}
	if seed == 0 {
		seed = 0xdeadbeefcafebabe
	}
	p := &Player{
		Account:            account,
		Nick:               nick,
		Stage:              StageBusiness,
		Universe:           1,
		CreatedAt:          nowUnix,
		LastTick:           nowUnix,
		LastActive:         nowUnix,
		Price:              0.25,
		Wire:               1000,
		WireSupplyPerSpool: 1000,
		WirePrice:          20,
		WireBasePrice:      20,
		MarketingLevel:     1,
		MarketingBonus:     1,
		AutoClipperMult:    1,
		MegaClipperMult:    1,
		Trust:              2,
		NextTrustClips:     3000,
		FibPrev:            2000,
		FibCurr:            3000,
		Processors:         1,
		Memory:             1,
		CreatMult:          1,
		InvestLevel:        1,
		InvestRisk:         1,
		UnlockedStrategies: 1 << StratRandom,
		ActiveStrategy:     StratRandom,
		FactoryMult:        1,
		DroneMult:          1,
		SwarmSlider:        0.5,
		MomentumBonus:      1,
		RNGState:           seed,
	}
	p.DemandCache = ComputeDemand(p)
	return p
}

// HasProject reports whether project bit is completed.
func (p *Player) HasProject(bit uint8) bool {
	if bit >= 64 {
		return false
	}
	return (p.CompletedProjects & (uint64(1) << bit)) != 0
}

// SetProject marks a project bit as completed.
func (p *Player) SetProject(bit uint8) {
	if bit < 64 {
		p.CompletedProjects |= uint64(1) << bit
	}
}

// HasStrategy reports whether a PD strategy is unlocked.
func (p *Player) HasStrategy(id uint8) bool {
	if id >= NumStrategies {
		return false
	}
	return (p.UnlockedStrategies & (uint16(1) << id)) != 0
}

// MaxOps returns the player's current operations capacity.
func (p *Player) MaxOps() float64 {
	return float64(p.Memory) * 1000.0
}

// ProbeTrustUsed returns total probe trust points currently assigned.
func (p *Player) ProbeTrustUsed() int64 {
	return p.PD_Speed + p.PD_Explore + p.PD_Rep + p.PD_Haz + p.PD_Fac + p.PD_Harv + p.PD_Wire + p.PD_Combat
}

// NextRNG returns a fast deterministic pseudo-random float64 in [0, 1).
func (p *Player) NextRNG() float64 {
	x := p.RNGState
	if x == 0 {
		x = 0x9e3779b97f4a7c15
	}
	x ^= x >> 12
	x ^= x << 25
	x ^= x >> 27
	p.RNGState = x
	return float64((x*2685821657736338717)>>11) / float64(uint64(1)<<53)
}

// SanitizePlayer guarantees no NaN, Inf, negative resources, or out-of-range states.
func SanitizePlayer(p *Player) {
	if p == nil {
		return
	}
	if p.Stage < StageBusiness || p.Stage > StageComplete {
		p.Stage = StageBusiness
	}
	if p.Universe < 1 {
		p.Universe = 1
	}
	p.Clips = clampNonNeg(p.Clips)
	p.UnusedClips = clampNonNeg(p.UnusedClips)
	if p.UnusedClips > p.Clips {
		p.UnusedClips = p.Clips
	}
	p.TotalClips = clampNonNeg(p.TotalClips)
	if p.TotalClips < p.Clips {
		p.TotalClips = p.Clips
	}

	p.Funds = clampNonNeg(p.Funds)
	if !isFinite(p.Price) || p.Price < 0.01 {
		p.Price = 0.01
	} else if p.Price > 1000.0 {
		p.Price = 1000.0
	}
	p.Wire = clampNonNeg(p.Wire)
	if !isFinite(p.WireSupplyPerSpool) || p.WireSupplyPerSpool < 100 {
		p.WireSupplyPerSpool = 1000
	}
	if !isFinite(p.WirePrice) || p.WirePrice < 1 {
		p.WirePrice = 20
	} else if p.WirePrice > 1e12 {
		p.WirePrice = 1e12
	}
	if !isFinite(p.WireBasePrice) || p.WireBasePrice < 1 {
		p.WireBasePrice = 20
	}
	p.WirePhase = clampFinite(p.WirePhase, -1e6, 1e6)

	if p.MarketingLevel < 1 {
		p.MarketingLevel = 1
	}
	if !isFinite(p.MarketingBonus) || p.MarketingBonus < 1 {
		p.MarketingBonus = 1
	}
	if p.AutoClippers < 0 {
		p.AutoClippers = 0
	}
	if !isFinite(p.AutoClipperMult) || p.AutoClipperMult < 1 {
		p.AutoClipperMult = 1
	}
	if p.MegaClippers < 0 {
		p.MegaClippers = 0
	}
	if !isFinite(p.MegaClipperMult) || p.MegaClipperMult < 1 {
		p.MegaClipperMult = 1
	}
	p.LastCPS = clampNonNeg(p.LastCPS)
	p.DemandCache = clampNonNeg(p.DemandCache)

	if p.Trust < 2 {
		p.Trust = 2
	}
	if p.Processors < 1 {
		p.Processors = 1
	}
	if p.Memory < 1 {
		p.Memory = 1
	}
	if !isFinite(p.NextTrustClips) || p.NextTrustClips < 3000 {
		p.NextTrustClips = 3000
	}
	if !isFinite(p.FibPrev) || p.FibPrev < 1000 {
		p.FibPrev = 2000
	}
	if !isFinite(p.FibCurr) || p.FibCurr < p.FibPrev {
		p.FibCurr = 3000
	}
	p.Ops = clampFinite(p.Ops, 0, p.MaxOps())
	p.Creativity = clampNonNeg(p.Creativity)
	if !isFinite(p.CreatMult) || p.CreatMult < 1 {
		p.CreatMult = 1
	}
	if p.QCompChips < 0 {
		p.QCompChips = 0
	} else if p.QCompChips > 10 {
		p.QCompChips = 10
	}
	p.QCompPhase = clampFinite(p.QCompPhase, -1e6, 1e6)

	p.InvestBank = clampNonNeg(p.InvestBank)
	p.InvestStocks = clampNonNeg(p.InvestStocks)
	if p.InvestLevel < 1 {
		p.InvestLevel = 1
	}
	if p.InvestRisk > 2 {
		p.InvestRisk = 1
	}

	p.Yomi = clampNonNeg(p.Yomi)
	if p.UnlockedStrategies == 0 {
		p.UnlockedStrategies = 1 << StratRandom
	}
	if p.ActiveStrategy >= NumStrategies || !p.HasStrategy(p.ActiveStrategy) {
		p.ActiveStrategy = StratRandom
	}

	p.MatterConsumed = clampNonNeg(p.MatterConsumed)
	if p.MatterConsumed > EarthInitialMatter {
		p.MatterConsumed = EarthInitialMatter
	}
	p.AvailableMatter = clampNonNeg(p.AvailableMatter)
	p.AcquiredMatter = clampNonNeg(p.AcquiredMatter)
	p.HarvesterDrones = clampNonNeg(p.HarvesterDrones)
	p.WireDrones = clampNonNeg(p.WireDrones)
	p.Factories = clampNonNeg(p.Factories)
	if !isFinite(p.FactoryMult) || p.FactoryMult < 1 {
		p.FactoryMult = 1
	}
	if !isFinite(p.DroneMult) || p.DroneMult < 1 {
		p.DroneMult = 1
	}
	p.SolarFarms = clampNonNeg(p.SolarFarms)
	p.BatteryTowers = clampNonNeg(p.BatteryTowers)
	p.StoredPower = clampNonNeg(p.StoredPower)
	p.SwarmSlider = clampFinite(p.SwarmSlider, 0, 1)
	if p.SwarmGifts < 0 {
		p.SwarmGifts = 0
	}
	if !isFinite(p.MomentumBonus) || p.MomentumBonus < 1 {
		p.MomentumBonus = 1
	}

	p.UnexploredMatter = clampNonNeg(p.UnexploredMatter)
	p.ExploredPct = clampFinite(p.ExploredPct, 0, 100)
	p.ProbesLaunched = clampNonNeg(p.ProbesLaunched)
	p.ProbesActive = clampNonNeg(p.ProbesActive)
	p.ProbesLostHaz = clampNonNeg(p.ProbesLostHaz)
	p.ProbesLostDrift = clampNonNeg(p.ProbesLostDrift)
	p.ProbesLostComb = clampNonNeg(p.ProbesLostComb)
	p.Drifters = clampNonNeg(p.Drifters)
	p.Honor = clampNonNeg(p.Honor)
	if p.ProbeTrust < 0 {
		p.ProbeTrust = 0
	}
	if p.RNGState == 0 {
		p.RNGState = 0x9e3779b97f4a7c15
	}
}

func isFinite(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func safeFloatToInt64(v float64, maxVal int64) int64 {
	if math.IsNaN(v) || v <= 0 {
		return 0
	}
	if math.IsInf(v, 1) || v >= float64(maxVal) {
		return maxVal
	}
	return int64(v)
}

func clampNonNeg(v float64) float64 {
	if math.IsNaN(v) || v < 0 {
		return 0
	}
	if math.IsInf(v, 1) || v > MaxSafeFloat {
		return MaxSafeFloat
	}
	return v
}

func clampFinite(v, lo, hi float64) float64 {
	if math.IsNaN(v) {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
