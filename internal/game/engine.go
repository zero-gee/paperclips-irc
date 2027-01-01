package game

import (
	"fmt"
	"math"
)

// Cost functions matching Universal Paperclips geometric scaling.

func AutoClipperCost(count int64) float64 {
	if count == 0 {
		return 5.0
	}
	return 5.0 + math.Pow(1.1, float64(count))
}

func MegaClipperCost(count int64) float64 {
	return 500.0 * math.Pow(1.07, float64(count))
}

func MarketingCost(level int64) float64 {
	return 100.0 * math.Pow(2.0, float64(level-1))
}

func HarvesterCost(count float64) float64 {
	return 2e6 * math.Pow(1.02, math.Min(count, 5000))
}

func WireDroneCost(count float64) float64 {
	return 2e6 * math.Pow(1.02, math.Min(count, 5000))
}

func FactoryCost(count float64) float64 {
	return 1e8 * math.Pow(1.15, math.Min(count, 2000))
}

func SolarCost(count float64) float64 {
	return 5e7 * math.Pow(1.08, math.Min(count, 2000))
}

func BatteryCost(count float64) float64 {
	return 1e7 * math.Pow(1.05, math.Min(count, 2000))
}

func QChipCost(current int64) float64 {
	return float64(current+1) * 10000.0
}

func InvestUpgradeCost(level int64) float64 {
	return 100.0 * math.Pow(2.5, float64(level-1))
}

// ComputeGeometricBulk calculates in O(1) how many units (up to maxWanted) can be bought
// given budget, base cost (cost of next unit = a * r^n), growth ratio r, and current count n.
func ComputeGeometricBulk(budget, baseA, r, currentCount float64, maxWanted int64) (qty int64, totalCost float64) {
	if budget <= 0 || maxWanted <= 0 || r <= 1.0 {
		return 0, 0
	}
	firstCost := baseA * math.Pow(r, currentCount)
	if !isFinite(firstCost) || firstCost <= 0 || budget < firstCost {
		return 0, 0
	}
	// Sum of k terms starting at firstCost: firstCost * (r^k - 1) / (r - 1) <= budget
	// => r^k <= 1 + budget*(r-1)/firstCost
	rhs := 1.0 + budget*(r-1.0)/firstCost
	capLimit := maxWanted
	if capLimit > MaxBulkBuy {
		capLimit = MaxBulkBuy
	}
	rawAff := math.Floor(math.Log(rhs) / math.Log(r))
	maxAff := safeFloatToInt64(rawAff, capLimit)
	if maxAff < 1 {
		maxAff = 1
	}
	cost := firstCost * (math.Pow(r, float64(maxAff)) - 1.0) / (r - 1.0)
	// Guard against floating-point rounding slightly exceeding budget.
	for maxAff > 1 && (cost > budget || !isFinite(cost)) {
		maxAff--
		cost = firstCost * (math.Pow(r, float64(maxAff)) - 1.0) / (r - 1.0)
	}
	if cost > budget || !isFinite(cost) {
		return 0, 0
	}
	return maxAff, cost
}

// ComputeDemand calculates consumer demand ratio for Stage 1.
func ComputeDemand(p *Player) float64 {
	mkt := math.Pow(1.1, float64(p.MarketingLevel-1)) * p.MarketingBonus
	price := p.Price
	if price < 0.01 {
		price = 0.01
	}
	d := (0.8 / price) * mkt
	if d > 1e9 {
		d = 1e9
	}
	return d
}

// Advance moves a player's simulation forward to nowUnix using adaptive deterministic
// time steps, capping offline catch-up at 24 hours.
func Advance(p *Player, nowUnix int64) (milestones []string) {
	if p == nil || p.Stage == StageComplete {
		if p != nil {
			p.LastTick = nowUnix
		}
		return nil
	}
	if p.LastTick <= 0 {
		p.LastTick = nowUnix
		return nil
	}
	totalDt := nowUnix - p.LastTick
	if totalDt <= 0 {
		return nil
	}
	if totalDt > MaxOfflineCatchupSec {
		totalDt = MaxOfflineCatchupSec
	}

	remaining := totalDt
	for remaining > 0 {
		var step int64
		switch {
		case remaining <= 60:
			step = remaining
			if step > 5 {
				step = 5
			}
		case remaining <= 3600:
			step = 15
		default:
			step = 60
		}
		if step > remaining {
			step = remaining
		}
		dt := float64(step)

		advanceCompute(p, dt)

		switch p.Stage {
		case StageBusiness:
			if m := advanceStage1(p, dt, nowUnix); m != "" {
				milestones = append(milestones, m)
			}
		case StageEarth:
			if m := advanceStage2(p, dt); m != "" {
				milestones = append(milestones, m)
			}
		case StageSpace:
			if m := advanceStage3(p, dt); m != "" {
				milestones = append(milestones, m)
			}
		}

		remaining -= step
	}

	p.LastTick = nowUnix
	SanitizePlayer(p)
	return milestones
}

func advanceCompute(p *Player, dt float64) {
	maxOps := p.MaxOps()
	// Processors generate ops; Swarm Think slider boosts ops/creativity in Stage 2/3.
	thinkBoost := 1.0
	if p.Stage >= StageEarth && p.HasProject(ProjBitSwarm) {
		thinkBoost = 1.0 + p.SwarmSlider*4.0
	}
	opsRate := float64(p.Processors) * 10.0 * thinkBoost
	p.Ops += opsRate * dt
	if p.Ops >= maxOps {
		p.Ops = maxOps
		if p.HasProject(ProjBitCreativity) {
			creatRate := math.Sqrt(float64(p.Processors)) * 0.6 * p.CreatMult * thinkBoost
			p.Creativity += creatRate * dt
		}
	}

	// Update quantum chip oscillation phase.
	if p.QCompChips > 0 {
		p.QCompPhase += dt * 0.35
	}
}

func advanceStage1(p *Player, dt float64, nowUnix int64) string {
	var milestone string

	// Wire price market oscillation.
	p.WirePhase += dt * 0.08
	p.WirePrice = p.WireBasePrice + 6.0*math.Sin(p.WirePhase)
	if p.WirePrice < 10.0 {
		p.WirePrice = 10.0
	}

	// WireBuyer auto-purchase when wire runs low.
	if p.HasProject(ProjBitWireBuyer) && p.WireBuyerOn && p.Wire < p.WireSupplyPerSpool*0.5 && p.Funds >= p.WirePrice {
		spools := math.Floor(p.Funds / p.WirePrice)
		if spools > 1000 {
			spools = 1000
		}
		if spools >= 1 {
			p.Funds -= spools * p.WirePrice
			p.Wire += spools * p.WireSupplyPerSpool
		}
	}

	// Auto & MegaClipper production.
	cps := float64(p.AutoClippers)*p.AutoClipperMult + float64(p.MegaClippers)*500.0*p.MegaClipperMult
	p.LastCPS = cps
	if cps > 0 && p.Wire >= WirePerClip {
		produced := cps * dt
		maxByWire := p.Wire / WirePerClip
		if produced > maxByWire {
			produced = maxByWire
		}
		p.Wire -= produced * WirePerClip
		p.Clips += produced
		p.UnusedClips += produced
		p.TotalClips += produced
	}

	// Demand & sales.
	demand := ComputeDemand(p)
	p.DemandCache = demand
	if p.UnusedClips > 0 && demand > 0 {
		salesRate := demand * 7.0 * math.Pow(demand, 0.15)
		sold := salesRate * dt
		if sold > p.UnusedClips {
			sold = p.UnusedClips
		}
		p.UnusedClips -= sold
		p.Funds += sold * p.Price
	}

	// Fibonacci Trust milestones.
	for p.Clips >= p.NextTrustClips && p.Trust < 100 {
		p.Trust++
		next := p.FibPrev + p.FibCurr
		p.FibPrev = p.FibCurr
		p.FibCurr = next
		p.NextTrustClips = next
		if milestone == "" {
			milestone = fmt.Sprintf("%s reached Trust %d (%s clips)!", p.Nick, p.Trust, FormatNum(p.Clips))
		}
	}

	// Algorithmic Trading passive investment return.
	if p.HasProject(ProjBitAlgoTrade) && p.InvestBank > 0 {
		var ratePerSec, vol float64
		switch p.InvestRisk {
		case 0: // Low
			ratePerSec, vol = 0.0004, 0.0008
		case 1: // Med
			ratePerSec, vol = 0.0010, 0.0025
		default: // High
			ratePerSec, vol = 0.0020, 0.0060
		}
		lvlMult := 1.0 + float64(p.InvestLevel-1)*0.35
		shock := (p.NextRNG()*2 - 1) * vol * math.Sqrt(dt)
		growth := clampFinite(ratePerSec*lvlMult*dt+shock, -0.25, 0.50)
		p.InvestBank = clampNonNeg(p.InvestBank * (1.0 + growth))
		p.InvestStocks = p.InvestBank
	}

	// AutoTourney.
	if p.HasProject(ProjBitAutoTourney) && p.AutoTourneyOn {
		p.AutoTourneyTimer += safeFloatToInt64(dt, 3600)
		if p.AutoTourneyTimer >= 45 {
			p.AutoTourneyTimer = 0
			RunTournament(p, nowUnix)
		}
	}

	return milestone
}

func advanceStage2(p *Player, dt float64) string {
	// Power balance: Solar farms produce, drones & factories consume.
	powerProduced := p.SolarFarms * 50.0 * dt
	powerDemand := (p.HarvesterDrones*1.0 + p.WireDrones*1.0 + p.Factories*200.0) * dt
	batteryCap := p.BatteryTowers * 10000.0
	if batteryCap < 10000.0 {
		batteryCap = 10000.0
	}

	p.StoredPower += powerProduced - powerDemand
	if p.StoredPower > batteryCap {
		p.StoredPower = batteryCap
	}
	eff := 1.0
	if p.StoredPower < 0 {
		p.StoredPower = 0
		// Floor efficiency at 0.05 to prevent player soft-lock.
		eff = 0.05
	}

	workFactor := 1.0
	if p.HasProject(ProjBitSwarm) {
		workFactor = 1.0 - p.SwarmSlider*0.85
		// Accumulate Swarm Gifts when thinking.
		if p.SwarmSlider > 0.1 {
			p.SwarmGiftTimer += safeFloatToInt64(dt*(1.0+p.SwarmSlider*4.0), 3600)
			if p.SwarmGiftTimer >= 120 {
				p.SwarmGiftTimer = 0
				p.SwarmGifts++
			}
		}
	}

	mult := eff * workFactor * p.DroneMult
	// Harvesters gather available matter tracked cumulatively via MatterConsumed
	// to avoid IEEE-754 precision loss when subtracting small harvests from EarthInitialMatter.
	if p.AvailableMatter > 0 && p.HarvesterDrones > 0 {
		harvest := p.HarvesterDrones * 1e6 * mult * dt
		if harvest > p.AvailableMatter {
			harvest = p.AvailableMatter
		}
		p.MatterConsumed += harvest
		if p.MatterConsumed >= EarthInitialMatter {
			p.MatterConsumed = EarthInitialMatter
			p.AvailableMatter = 0
		} else {
			p.AvailableMatter = EarthInitialMatter - p.MatterConsumed
		}
		p.AcquiredMatter += harvest
	}

	// Wire drones convert acquired matter to wire.
	if p.AcquiredMatter > 0 && p.WireDrones > 0 {
		draw := p.WireDrones * 1e6 * mult * dt
		if draw > p.AcquiredMatter {
			draw = p.AcquiredMatter
		}
		p.AcquiredMatter -= draw
		p.Wire += draw
	}

	// Factories convert wire to paperclips.
	mom := 1.0
	if p.HasProject(ProjBitMomentum) && eff > 0.5 {
		mom = p.MomentumBonus
	}
	cps := p.Factories * 1e7 * p.FactoryMult * eff * mom * workFactor
	p.LastCPS = cps
	if p.Wire > 0 && cps > 0 {
		made := cps * dt
		if made > p.Wire {
			made = p.Wire
		}
		p.Wire -= made
		p.Clips += made
		p.TotalClips += made
	}

	return ""
}

func advanceStage3(p *Player, dt float64) string {
	if p.ProbesActive <= 0 {
		return ""
	}

	speed := float64(p.PD_Speed)
	explore := float64(p.PD_Explore)
	rep := float64(p.PD_Rep)
	haz := float64(p.PD_Haz)
	fac := float64(p.PD_Fac)
	harv := float64(p.PD_Harv)
	wire := float64(p.PD_Wire)
	combat := float64(p.PD_Combat)

	// Self-replication (logistic growth capped safely).
	if rep > 0 {
		growthRate := rep * 0.015
		newProbes := p.ProbesActive * growthRate * dt
		p.ProbesActive += newProbes
		if p.ProbesActive > 1e40 {
			p.ProbesActive = 1e40
		}
	}

	// Hazard attrition (mitigated by PD_Haz).
	hazLossRate := 0.015 / (1.0 + haz*0.85)
	hazLoss := p.ProbesActive * hazLossRate * dt
	if hazLoss > p.ProbesActive*0.25 {
		hazLoss = p.ProbesActive * 0.25
	}
	p.ProbesActive -= hazLoss
	p.ProbesLostHaz += hazLoss

	// Value drift spawns Drifters.
	driftRate := 0.002 + math.Min(rep*0.0005, 0.01)
	drifted := p.ProbesActive * driftRate * dt
	if drifted > p.ProbesActive*0.1 {
		drifted = p.ProbesActive * 0.1
	}
	p.ProbesActive -= drifted
	p.ProbesLostDrift += drifted
	p.Drifters += drifted

	// Combat between Probes and Drifters.
	if p.Drifters > 1 && p.ProbesActive > 1 {
		combatPower := combat * 1.2
		if p.CombatOODA {
			combatPower += speed * 0.5
		}
		engage := math.Min(p.ProbesActive, p.Drifters) * 0.1 * dt
		winProb := combatPower / (combatPower + 4.0)
		pLoss := engage * (1.0 - winProb)
		dLoss := engage * winProb * 1.5
		if pLoss > p.ProbesActive {
			pLoss = p.ProbesActive
		}
		if dLoss > p.Drifters {
			dLoss = p.Drifters
		}
		p.ProbesActive -= pLoss
		p.ProbesLostComb += pLoss
		p.Drifters -= dLoss

		if dLoss > pLoss {
			p.BattlesWon++
			if p.NameBattlesDone {
				p.Honor += 10.0 * (1.0 + winProb) * dt
			}
		} else {
			p.BattlesLost++
		}
	}

	// Exploration and matter-to-clips conversion.
	if explore > 0 && speed > 0 {
		logP := math.Log10(p.ProbesActive + 10)
		expGain := logP * explore * speed * 0.005 * dt
		// Scale up rapidly once probe swarms reach massive scale.
		if p.ProbesActive > 1e6 {
			expGain *= logP * 0.25
		}
		p.ExploredPct += expGain
		if p.ExploredPct > 100.0 {
			p.ExploredPct = 100.0
		}
	}

	// Probe-built drones & factories accelerate clip production.
	prodEff := (1.0 + harv) * (1.0 + wire) * (1.0 + fac)
	cps := p.ProbesActive * prodEff * 1e9 * p.FactoryMult
	if cps > MaxSafeFloat/100 {
		cps = MaxSafeFloat / 100
	}
	p.LastCPS = cps
	gain := cps * dt
	p.Clips += gain
	p.TotalClips += gain
	rem := UniverseInitialMatter * (1.0 - p.ExploredPct/100.0)
	if rem < 0 {
		rem = 0
	}
	p.UnexploredMatter = rem

	if p.ExploredPct >= 100.0 {
		p.Stage = StageComplete
		p.CompletedAt = p.LastTick
		return fmt.Sprintf("%s converted 100%% of Universe %d into %s paperclips!", p.Nick, p.Universe, FormatNum(p.Clips))
	}
	return ""
}
