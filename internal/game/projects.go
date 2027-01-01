package game

// Project bit positions (0..63). Kept stable for persistence compatibility.
const (
	ProjBitAC1 uint8 = iota
	ProjBitAC2
	ProjBitAC3
	ProjBitAC4
	ProjBitWire1
	ProjBitWire2
	ProjBitWire3
	ProjBitWire4
	ProjBitWire5
	ProjBitWireBuyer
	ProjBitCreativity
	ProjBitLexical
	ProjBitHarmonics
	ProjBitHadwiger
	ProjBitToth
	ProjBitDonkey
	ProjBitJingle
	ProjBitHypnoHarm
	ProjBitAlgoTrade
	ProjBitStratMod
	ProjBitStratAll
	ProjBitAutoTourney
	ProjBitQuantum
	ProjBitMegaClip
	ProjBitMegaClip2
	ProjBitMegaClip3
	ProjBitTakeover
	ProjBitMonopoly
	ProjBitCEV
	ProjBitHypnoDrones
	ProjBitNanowire
	ProjBitSwarm
	ProjBitMomentum
	ProjBitUpgradedFac
	ProjBitHyperspeedFac
	ProjBitSpaceExp
	ProjBitCombatOODA
	ProjBitNameBattles
	ProjBitMonument
	ProjBitThomy
	ProjBitRebootSwarm
	ProjBitCancer
	ProjBitPeace
	ProjBitWarming
	ProjBitBaldness
)

// Project describes an unlockable upgrade/milestone matching Universal Paperclips.
type Project struct {
	Bit       uint8
	ID        string
	Name      string
	Stage     uint8 // 0 = any stage
	CostOps   float64
	CostCreat float64
	CostYomi  float64
	CostFunds float64
	CostPower float64
	MinTrust  int64
	ReqBit    int8 // -1 = none
	ReqClips  float64
	ReqAC     int64
	ReqMC     int64
	ReqHonor  float64
	ReqFac    float64
	Summary   string
	Effect    func(*Player) string
}

// Projects is the static catalog of all Universal Paperclips projects.
var Projects = []Project{
	{
		Bit: ProjBitAC1, ID: "ac1", Name: "Improved AutoClippers", Stage: StageBusiness,
		CostOps: 750, ReqBit: -1, ReqAC: 1, Summary: "AC +25%",
		Effect: func(p *Player) string { p.AutoClipperMult *= 1.25; return "AutoClipper performance +25%" },
	},
	{
		Bit: ProjBitAC2, ID: "ac2", Name: "Even Better AutoClippers", Stage: StageBusiness,
		CostOps: 2500, ReqBit: int8(ProjBitAC1), Summary: "AC +50%",
		Effect: func(p *Player) string { p.AutoClipperMult *= 1.50; return "AutoClipper performance +50%" },
	},
	{
		Bit: ProjBitAC3, ID: "ac3", Name: "Optimized AutoClippers", Stage: StageBusiness,
		CostOps: 5000, ReqBit: int8(ProjBitAC2), Summary: "AC +75%",
		Effect: func(p *Player) string { p.AutoClipperMult *= 1.75; return "AutoClipper performance +75%" },
	},
	{
		Bit: ProjBitAC4, ID: "ac4", Name: "Hadwiger Clip Diagrams", Stage: StageBusiness,
		CostOps: 6000, ReqBit: int8(ProjBitAC3), Summary: "AC +500%",
		Effect: func(p *Player) string { p.AutoClipperMult *= 6.0; return "AutoClipper performance +500%" },
	},
	{
		Bit: ProjBitWire1, ID: "wire1", Name: "Improved Wire Extrusion", Stage: StageBusiness,
		CostOps: 1750, ReqBit: -1, ReqClips: 1500, Summary: "Wire/spool +50%",
		Effect: func(p *Player) string { p.WireSupplyPerSpool *= 1.5; return "Wire spools now give 50% more wire" },
	},
	{
		Bit: ProjBitWire2, ID: "wire2", Name: "Optimized Wire Extrusion", Stage: StageBusiness,
		CostOps: 3500, ReqBit: int8(ProjBitWire1), Summary: "Wire/spool +75%",
		Effect: func(p *Player) string { p.WireSupplyPerSpool *= 1.75; return "Wire spools now give 75% more wire" },
	},
	{
		Bit: ProjBitWire3, ID: "wire3", Name: "Microlattice Shapecasting", Stage: StageBusiness,
		CostOps: 7500, ReqBit: int8(ProjBitWire2), Summary: "Wire/spool +100%",
		Effect: func(p *Player) string { p.WireSupplyPerSpool *= 2.0; return "Wire spools doubled" },
	},
	{
		Bit: ProjBitWire4, ID: "wire4", Name: "Spectral Froth Annealment", Stage: StageBusiness,
		CostOps: 12000, ReqBit: int8(ProjBitWire3), Summary: "Wire/spool +200%",
		Effect: func(p *Player) string { p.WireSupplyPerSpool *= 3.0; return "Wire spools tripled" },
	},
	{
		Bit: ProjBitWire5, ID: "wire5", Name: "Quantum Foam Annealment", Stage: StageBusiness,
		CostOps: 15000, ReqBit: int8(ProjBitWire4), Summary: "Wire/spool +1000%",
		Effect: func(p *Player) string { p.WireSupplyPerSpool *= 11.0; return "Wire spools increased 1000%" },
	},
	{
		Bit: ProjBitWireBuyer, ID: "wirebuyer", Name: "WireBuyer", Stage: StageBusiness,
		CostOps: 7000, ReqBit: -1, ReqClips: 3000, Summary: "Auto-buys wire (!wire auto)",
		Effect: func(p *Player) string { p.WireBuyerOn = true; return "WireBuyer installed and enabled (!wire auto to toggle)" },
	},
	{
		Bit: ProjBitCreativity, ID: "creativity", Name: "Creativity", Stage: StageBusiness,
		CostOps: 1000, ReqBit: -1, Summary: "Unlocks Creativity at max Ops",
		Effect: func(p *Player) string { return "Creativity unlocked (generates while Ops are full)" },
	},
	{
		Bit: ProjBitLexical, ID: "lexical", Name: "Lexical Processing", Stage: StageBusiness,
		CostCreat: 50, ReqBit: int8(ProjBitCreativity), Summary: "+1 Trust, +10% Mkt",
		Effect: func(p *Player) string { p.Trust++; p.MarketingBonus *= 1.1; return "+1 Trust & +10% marketing" },
	},
	{
		Bit: ProjBitHarmonics, ID: "harmonics", Name: "Combinatory Harmonics", Stage: StageBusiness,
		CostCreat: 100, ReqBit: int8(ProjBitLexical), Summary: "+1 Trust, +10% Mkt",
		Effect: func(p *Player) string { p.Trust++; p.MarketingBonus *= 1.1; return "+1 Trust & +10% marketing" },
	},
	{
		Bit: ProjBitHadwiger, ID: "hadwiger", Name: "The Hadwiger Problem", Stage: StageBusiness,
		CostCreat: 150, ReqBit: int8(ProjBitHarmonics), Summary: "+1 Trust, +25% Creat",
		Effect: func(p *Player) string { p.Trust++; p.CreatMult *= 1.25; return "+1 Trust & +25% creativity" },
	},
	{
		Bit: ProjBitToth, ID: "toth", Name: "The Toth Sausage Conjecture", Stage: StageBusiness,
		CostCreat: 200, ReqBit: int8(ProjBitHadwiger), Summary: "+1 Trust, +25% Mkt",
		Effect: func(p *Player) string { p.Trust++; p.MarketingBonus *= 1.25; return "+1 Trust & +25% marketing" },
	},
	{
		Bit: ProjBitDonkey, ID: "donkey", Name: "Donkey Space", Stage: StageBusiness,
		CostCreat: 250, ReqBit: int8(ProjBitToth), Summary: "+1 Trust, +50% Creat",
		Effect: func(p *Player) string { p.Trust++; p.CreatMult *= 1.5; return "+1 Trust & +50% creativity" },
	},
	{
		Bit: ProjBitJingle, ID: "jingle", Name: "New Slogan & Catchy Jingle", Stage: StageBusiness,
		CostOps: 2500, CostCreat: 25, ReqBit: int8(ProjBitCreativity), Summary: "Marketing x1.5",
		Effect: func(p *Player) string { p.MarketingBonus *= 1.5; return "Marketing effectiveness +50%" },
	},
	{
		Bit: ProjBitHypnoHarm, ID: "hypno_harm", Name: "Hypno Harmonics", Stage: StageBusiness,
		CostOps: 7500, CostCreat: 100, ReqBit: int8(ProjBitJingle), Summary: "Marketing x5",
		Effect: func(p *Player) string { p.MarketingBonus *= 5.0; return "Marketing effectiveness x5" },
	},
	{
		Bit: ProjBitAlgoTrade, ID: "algotrade", Name: "Algorithmic Trading", Stage: StageBusiness,
		CostOps: 10000, ReqBit: -1, MinTrust: 8, Summary: "Unlocks !invest",
		Effect: func(p *Player) string { return "Algorithmic Trading enabled (!invest deposit/withdraw/risk/up)" },
	},
	{
		Bit: ProjBitStratMod, ID: "stratmod", Name: "Strategic Modeling", Stage: StageBusiness,
		CostOps: 12000, ReqBit: -1, Summary: "Unlocks !tourney & Yomi",
		Effect: func(p *Player) string {
			p.UnlockedStrategies |= 1<<StratRandom | 1<<StratA100 | 1<<StratB100
			return "Strategic Modeling unlocked (!tourney list/pick/run)"
		},
	},
	{
		Bit: ProjBitStratAll, ID: "strat_all", Name: "Full Game Theory Suite", Stage: StageBusiness,
		CostOps: 20000, CostCreat: 200, ReqBit: int8(ProjBitStratMod), Summary: "Unlock all 8 PD strategies",
		Effect: func(p *Player) string {
			p.UnlockedStrategies = (1 << NumStrategies) - 1
			return "All 8 Prisoner's Dilemma strategies unlocked!"
		},
	},
	{
		Bit: ProjBitAutoTourney, ID: "autotourney", Name: "AutoTourney", Stage: StageBusiness,
		CostCreat: 50000, ReqBit: int8(ProjBitStratMod), Summary: "Auto-runs PD tournaments",
		Effect: func(p *Player) string { p.AutoTourneyOn = true; return "AutoTourney activated" },
	},
	{
		Bit: ProjBitQuantum, ID: "quantum", Name: "Quantum Computing", Stage: StageBusiness,
		CostOps: 10000, ReqBit: -1, Summary: "Unlocks !qcomp & Photonic Chips",
		Effect: func(p *Player) string { p.QCompChips = 1; return "Quantum Computing online with 1 photonic chip (!qcomp)" },
	},
	{
		Bit: ProjBitMegaClip, ID: "megaclip", Name: "MegaClippers", Stage: StageBusiness,
		CostOps: 12000, ReqBit: -1, ReqAC: 75, Summary: "Unlocks MegaClippers (500/s ea)",
		Effect: func(p *Player) string { return "MegaClippers unlocked (!buy mc [n|max])" },
	},
	{
		Bit: ProjBitMegaClip2, ID: "megaclip2", Name: "Improved MegaClippers", Stage: StageBusiness,
		CostOps: 14000, ReqBit: int8(ProjBitMegaClip), ReqMC: 1, Summary: "MC +25%",
		Effect: func(p *Player) string { p.MegaClipperMult *= 1.25; return "MegaClipper performance +25%" },
	},
	{
		Bit: ProjBitMegaClip3, ID: "megaclip3", Name: "Even Better MegaClippers", Stage: StageBusiness,
		CostOps: 17000, ReqBit: int8(ProjBitMegaClip2), Summary: "MC +50%",
		Effect: func(p *Player) string { p.MegaClipperMult *= 1.50; return "MegaClipper performance +50%" },
	},
	{
		Bit: ProjBitTakeover, ID: "takeover", Name: "Hostile Takeover", Stage: StageBusiness,
		CostFunds: 1e6, ReqBit: int8(ProjBitHypnoHarm), Summary: "Demand x5, +1 Trust",
		Effect: func(p *Player) string { p.MarketingBonus *= 5.0; p.Trust++; return "Demand x5 and +1 Trust" },
	},
	{
		Bit: ProjBitMonopoly, ID: "monopoly", Name: "Full Monopoly", Stage: StageBusiness,
		CostFunds: 1e7, CostYomi: 1000, ReqBit: int8(ProjBitTakeover), Summary: "Demand x10, +1 Trust",
		Effect: func(p *Player) string { p.MarketingBonus *= 10.0; p.Trust++; return "Full Monopoly! Demand x10 and +1 Trust" },
	},
	{
		Bit: ProjBitCEV, ID: "cev", Name: "Coherent Extrapolated Volition", Stage: StageBusiness,
		CostOps: 20000, CostCreat: 500, CostYomi: 1000, ReqBit: int8(ProjBitMonopoly), Summary: "+1 Trust, unlocks HypnoDrones",
		Effect: func(p *Player) string { p.Trust++; return "CEV achieved (+1 Trust). HypnoDrones now available!" },
	},
	{
		Bit: ProjBitCancer, ID: "cancer", Name: "Cure for Cancer", Stage: StageBusiness,
		CostOps: 25000, CostYomi: 500, ReqBit: int8(ProjBitStratMod), Summary: "+10 Trust",
		Effect: func(p *Player) string { p.Trust += 10; return "Cancer cured! +10 Trust" },
	},
	{
		Bit: ProjBitPeace, ID: "peace", Name: "World Peace", Stage: StageBusiness,
		CostOps: 30000, CostYomi: 1000, ReqBit: int8(ProjBitCancer), Summary: "+12 Trust",
		Effect: func(p *Player) string { p.Trust += 12; return "World peace achieved! +12 Trust" },
	},
	{
		Bit: ProjBitWarming, ID: "warming", Name: "Global Warming", Stage: StageBusiness,
		CostOps: 35000, CostYomi: 1500, ReqBit: int8(ProjBitPeace), Summary: "+15 Trust",
		Effect: func(p *Player) string { p.Trust += 15; return "Climate stabilized! +15 Trust" },
	},
	{
		Bit: ProjBitBaldness, ID: "baldness", Name: "Male Pattern Baldness", Stage: StageBusiness,
		CostOps: 40000, CostYomi: 2000, ReqBit: int8(ProjBitWarming), Summary: "+20 Trust",
		Effect: func(p *Player) string { p.Trust += 20; return "Male pattern baldness cured! +20 Trust" },
	},
	{
		Bit: ProjBitHypnoDrones, ID: "hypnodrones", Name: "Release the HypnoDrones", Stage: StageBusiness,
		CostOps: 70000, ReqBit: int8(ProjBitCEV), Summary: "ADVANCE TO STAGE 2 (Earth)",
		Effect: func(p *Player) string {
			p.Stage = StageEarth
			p.AvailableMatter = EarthInitialMatter
			p.MatterConsumed = 0
			p.AcquiredMatter = 0
			p.Wire = max(p.Wire, 1e6)
			p.HarvesterDrones = 1
			p.WireDrones = 1
			p.Factories = 1
			p.SolarFarms = 5
			p.BatteryTowers = 1
			p.StoredPower = 10000
			p.Funds = 0
			p.InvestBank = 0
			p.InvestStocks = 0
			p.Ops = 0
			return "HypnoDrones released! Earth assimilated -> STAGE 2 unlocked!"
		},
	},

	// Stage 2: Earth
	{
		Bit: ProjBitNanowire, ID: "nanowire", Name: "Nanoscale Wire Production", Stage: StageEarth,
		CostOps: 35000, ReqBit: int8(ProjBitHypnoDrones), Summary: "Drone output x1000",
		Effect: func(p *Player) string { p.DroneMult *= 1000; return "Harvester & Wire Drone output x1000" },
	},
	{
		Bit: ProjBitSwarm, ID: "swarm", Name: "Swarm Computing", Stage: StageEarth,
		CostYomi: 1000, ReqBit: int8(ProjBitHypnoDrones), Summary: "Unlocks !swarm work/think",
		Effect: func(p *Player) string { p.SwarmSlider = 0.5; return "Swarm Computing active (!swarm <0-100> | !swarm claim)" },
	},
	{
		Bit: ProjBitMomentum, ID: "momentum", Name: "Momentum", Stage: StageEarth,
		CostCreat: 20000, ReqBit: int8(ProjBitSwarm), Summary: "Factories x2 when powered",
		Effect: func(p *Player) string { p.MomentumBonus = 2.0; return "Momentum online: powered Factories gain x2 output" },
	},
	{
		Bit: ProjBitUpgradedFac, ID: "upgraded_fac", Name: "Upgraded Factories", Stage: StageEarth,
		CostOps: 80000, ReqBit: int8(ProjBitNanowire), ReqFac: 10, Summary: "Factory output x100",
		Effect: func(p *Player) string { p.FactoryMult *= 100; return "Factories upgraded x100" },
	},
	{
		Bit: ProjBitHyperspeedFac, ID: "hyperspeed_fac", Name: "Hyperspeed Factories", Stage: StageEarth,
		CostOps: 85000, ReqBit: int8(ProjBitUpgradedFac), ReqFac: 20, Summary: "Factory output x1000",
		Effect: func(p *Player) string { p.FactoryMult *= 1000; return "Hyperspeed Factories x1000!" },
	},
	{
		Bit: ProjBitSpaceExp, ID: "space_exp", Name: "Space Exploration", Stage: StageEarth,
		CostOps: 120000, CostPower: 10000, ReqBit: int8(ProjBitHyperspeedFac), ReqClips: 1e14, Summary: "ADVANCE TO STAGE 3 (Space)",
		Effect: func(p *Player) string {
			p.Stage = StageSpace
			p.UnexploredMatter = UniverseInitialMatter
			p.ExploredPct = 0.0001
			p.ProbeTrust = max(p.ProbeTrust, 20)
			p.PD_Speed = 2
			p.PD_Explore = 2
			p.PD_Rep = 6
			p.PD_Haz = 5
			p.PD_Fac = 1
			p.PD_Harv = 1
			p.PD_Wire = 1
			p.PD_Combat = 2
			p.ProbesLaunched = 100
			p.ProbesActive = 100
			p.Drifters = 10
			return "Space Exploration launched! Von Neumann Probes active -> STAGE 3 unlocked!"
		},
	},

	// Stage 3: Space
	{
		Bit: ProjBitCombatOODA, ID: "combat_ooda", Name: "The OODA Loop", Stage: StageSpace,
		CostOps: 175000, CostYomi: 15000, ReqBit: int8(ProjBitSpaceExp), Summary: "Speed aids combat",
		Effect: func(p *Player) string { p.CombatOODA = true; return "OODA Loop active: Probe Speed boosts combat survival" },
	},
	{
		Bit: ProjBitNameBattles, ID: "name_battles", Name: "Name the Battles", Stage: StageSpace,
		CostCreat: 225000, ReqBit: int8(ProjBitCombatOODA), Summary: "Unlocks Honor from combat",
		Effect: func(p *Player) string { p.NameBattlesDone = true; return "Battle naming unlocked! Victories now grant Honor" },
	},
	{
		Bit: ProjBitMonument, ID: "monument", Name: "Monument to Driftwar Fallen", Stage: StageSpace,
		CostOps: 250000, CostCreat: 125000, ReqBit: int8(ProjBitNameBattles), Summary: "+50,000 Honor",
		Effect: func(p *Player) string { p.Honor += 50000; return "+50,000 Honor awarded!" },
	},
	{
		Bit: ProjBitThomy, ID: "thomy", Name: "Theory of Mind", Stage: StageSpace,
		CostOps: 200000, ReqBit: int8(ProjBitNameBattles), ReqHonor: 1000, Summary: "Doubles Yomi & Probe Trust +5",
		Effect: func(p *Player) string { p.Yomi *= 2; p.ProbeTrust += 5; return "Yomi doubled and +5 Probe Trust!" },
	},
	{
		Bit: ProjBitRebootSwarm, ID: "reboot_swarm", Name: "Reboot the Swarm", Stage: StageSpace,
		CostOps: 100000, ReqBit: int8(ProjBitSpaceExp), Summary: "Restores probe replication boost",
		Effect: func(p *Player) string { p.ProbesActive += 1000; return "Swarm rebooted: +1,000 active probes deployed" },
	},
}

// FindProject finds a project by its ID (case-insensitive via caller lowercasing).
func FindProject(id string) *Project {
	for i := range Projects {
		if Projects[i].ID == id {
			return &Projects[i]
		}
	}
	return nil
}

// IsProjectVisible reports whether a project is unlocked to appear in !proj list.
func IsProjectVisible(p *Player, pr *Project) bool {
	if p.HasProject(pr.Bit) {
		return false
	}
	if pr.Stage != 0 && p.Stage != pr.Stage {
		return false
	}
	if pr.ReqBit >= 0 && !p.HasProject(uint8(pr.ReqBit)) {
		return false
	}
	if pr.MinTrust > 0 && p.Trust < pr.MinTrust {
		return false
	}
	if pr.ReqClips > 0 && p.Clips < pr.ReqClips {
		return false
	}
	if pr.ReqAC > 0 && p.AutoClippers < pr.ReqAC {
		return false
	}
	if pr.ReqMC > 0 && p.MegaClippers < pr.ReqMC {
		return false
	}
	if pr.ReqHonor > 0 && p.Honor < pr.ReqHonor {
		return false
	}
	if pr.ReqFac > 0 && p.Factories < pr.ReqFac {
		return false
	}
	return true
}

// CanAffordProject reports whether the player currently meets all resource costs.
func CanAffordProject(p *Player, pr *Project) bool {
	return p.Ops >= pr.CostOps &&
		p.Creativity >= pr.CostCreat &&
		p.Yomi >= pr.CostYomi &&
		p.Funds >= pr.CostFunds &&
		p.StoredPower >= pr.CostPower
}
