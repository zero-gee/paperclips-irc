package game

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ActionClip performs manual paperclip production.
func ActionClip(p *Player, count int64) (string, error) {
	if p.Stage != StageBusiness {
		return "Manual clipping is only needed in Stage 1 (your factories handle production now).", nil
	}
	if count <= 0 {
		count = 1
	}
	if count > 100 {
		count = 100
	}
	if p.Wire < WirePerClip {
		return fmt.Sprintf("Out of wire! Use !wire to buy a spool (%s).", FormatMoney(p.WirePrice)), nil
	}
	made := float64(count)
	maxByWire := math.Floor(p.Wire / WirePerClip)
	if made > maxByWire {
		made = maxByWire
	}
	p.Wire -= made * WirePerClip
	p.Clips += made
	p.UnusedClips += made
	p.TotalClips += made
	var buf [96]byte
	b := buf[:0]
	b = append(b, '+')
	b = appendNum(b, made)
	b = append(b, " clip(s) | Clips:"...)
	b = appendNum(b, p.Clips)
	b = append(b, " (inv:"...)
	b = appendNum(b, p.UnusedClips)
	b = append(b, ") Wire:"...)
	b = appendNum(b, p.Wire)
	return string(b), nil
}

// ActionSetPrice sets the paperclip selling price in Stage 1.
func ActionSetPrice(p *Player, price float64) (string, error) {
	if p.Stage != StageBusiness {
		return "Pricing only applies in Stage 1.", nil
	}
	if !isFinite(price) || price < 0.01 || price > 1000.0 {
		return "", fmt.Errorf("price must be between $0.01 and $1000.00")
	}
	p.Price = math.Round(price*100) / 100
	p.DemandCache = ComputeDemand(p)
	return fmt.Sprintf("Price set to $%.2f | Public Demand: %s%%", p.Price, FormatNum(p.DemandCache*100)), nil
}

// ActionBuyWire purchases wire spools in Stage 1.
func ActionBuyWire(p *Player, maxMode bool, spools int64) (string, error) {
	if p.Stage != StageBusiness {
		return "Wire spools are purchased in Stage 1 (Wire Drones handle wire in Stage 2).", nil
	}
	if p.WirePrice <= 0 {
		p.WirePrice = 20
	}
	var qty int64
	if maxMode {
		qty = safeFloatToInt64(math.Floor(p.Funds/p.WirePrice), MaxBulkBuy)
	} else {
		if spools <= 0 {
			spools = 1
		}
		if spools > MaxBulkBuy {
			return "", fmt.Errorf("quantity too large (max %d)", MaxBulkBuy)
		}
		qty = spools
	}
	if qty <= 0 || p.Funds < p.WirePrice {
		return fmt.Sprintf("Insufficient funds (%s) for wire (%s/spool).", FormatMoney(p.Funds), FormatMoney(p.WirePrice)), nil
	}
	cost := float64(qty) * p.WirePrice
	if cost > p.Funds {
		qty = safeFloatToInt64(math.Floor(p.Funds/p.WirePrice), qty)
		cost = float64(qty) * p.WirePrice
	}
	if qty <= 0 {
		return fmt.Sprintf("Insufficient funds (%s) for wire (%s/spool).", FormatMoney(p.Funds), FormatMoney(p.WirePrice)), nil
	}
	p.Funds -= cost
	gain := float64(qty) * p.WireSupplyPerSpool
	p.Wire += gain
	return fmt.Sprintf("Bought %d spool(s) (+%s wire) for %s | Wire:%s Funds:%s",
		qty, FormatNum(gain), FormatMoney(cost), FormatNum(p.Wire), FormatMoney(p.Funds)), nil
}

// ActionToggleWireBuyer toggles the WireBuyer upgrade.
func ActionToggleWireBuyer(p *Player) (string, error) {
	if !p.HasProject(ProjBitWireBuyer) {
		return "WireBuyer not unlocked yet (!proj buy wirebuyer).", nil
	}
	p.WireBuyerOn = !p.WireBuyerOn
	state := "OFF"
	if p.WireBuyerOn {
		state = "ON"
	}
	return "WireBuyer is now " + state + ".", nil
}

// ActionBuy purchases clippers, marketing, compute, drones, factories, or power buildings.
func ActionBuy(p *Player, item string, qty int64, buyMax bool) (string, error) {
	item = strings.ToLower(item)
	if !buyMax && qty <= 0 {
		qty = 1
	}
	if qty > MaxBulkBuy {
		return "", fmt.Errorf("quantity must be <= %d", MaxBulkBuy)
	}
	limit := qty
	if buyMax {
		limit = MaxBulkBuy
	}

	switch item {
	case "ac", "auto", "autoclipper", "autoclippers":
		if p.Stage != StageBusiness {
			return "AutoClippers are Stage 1 only.", nil
		}
		// Special case: first AutoClipper costs $5, then 5 + 1.1^n.
		bought := int64(0)
		spent := 0.0
		if p.AutoClippers == 0 && p.Funds >= 5.0 && limit >= 1 {
			p.Funds -= 5.0
			p.AutoClippers = 1
			bought = 1
			spent = 5.0
			limit--
		}
		if limit > 0 && p.Funds > 0 {
			// Approximate 5 + 1.1^n cleanly using geometric bulk on 1.1^n with buffer check.
			remBudget := p.Funds
			n, cost := ComputeGeometricBulk(remBudget, 1.0, 1.1, float64(p.AutoClippers), limit)
			for n > 0 && cost+5.0*float64(n) > remBudget {
				n--
				if n > 0 {
					cost = math.Pow(1.1, float64(p.AutoClippers)) * (math.Pow(1.1, float64(n)) - 1.0) / 0.1
				} else {
					cost = 0
				}
			}
			if n > 0 {
				actual := cost + 5.0*float64(n)
				p.Funds -= actual
				p.AutoClippers += n
				bought += n
				spent += actual
			}
		}
		if bought == 0 {
			return fmt.Sprintf("Need %s for next AutoClipper (have %s).", FormatMoney(AutoClipperCost(p.AutoClippers)), FormatMoney(p.Funds)), nil
		}
		return fmt.Sprintf("Bought %d AC for %s | Total:%d Next:%s Funds:%s",
			bought, FormatMoney(spent), p.AutoClippers, FormatMoney(AutoClipperCost(p.AutoClippers)), FormatMoney(p.Funds)), nil

	case "mc", "mega", "megaclipper", "megaclippers":
		if p.Stage != StageBusiness || !p.HasProject(ProjBitMegaClip) {
			return "MegaClippers require Stage 1 project 'megaclip'.", nil
		}
		n, cost := ComputeGeometricBulk(p.Funds, 500.0, 1.07, float64(p.MegaClippers), limit)
		if n == 0 {
			return fmt.Sprintf("Need %s for next MegaClipper (have %s).", FormatMoney(MegaClipperCost(p.MegaClippers)), FormatMoney(p.Funds)), nil
		}
		p.Funds -= cost
		p.MegaClippers += n
		return fmt.Sprintf("Bought %d MC for %s | Total:%d Next:%s Funds:%s",
			n, FormatMoney(cost), p.MegaClippers, FormatMoney(MegaClipperCost(p.MegaClippers)), FormatMoney(p.Funds)), nil

	case "mkt", "marketing", "ad":
		if p.Stage != StageBusiness {
			return "Marketing is Stage 1 only.", nil
		}
		n, cost := ComputeGeometricBulk(p.Funds, 100.0, 2.0, float64(p.MarketingLevel-1), limit)
		if n == 0 {
			return fmt.Sprintf("Need %s for Marketing %d (have %s).", FormatMoney(MarketingCost(p.MarketingLevel)), p.MarketingLevel+1, FormatMoney(p.Funds)), nil
		}
		p.Funds -= cost
		p.MarketingLevel += n
		p.DemandCache = ComputeDemand(p)
		return fmt.Sprintf("Marketing -> Lvl %d (+%d) for %s | Dem:%s%% Funds:%s",
			p.MarketingLevel, n, FormatMoney(cost), FormatNum(p.DemandCache*100), FormatMoney(p.Funds)), nil

	case "proc", "processor", "processors":
		used := p.Processors + p.Memory - 2
		avail := p.Trust - used
		if avail <= 0 {
			return fmt.Sprintf("No free Trust (Trust:%d, P:%d, M:%d). Reach next Trust milestone!", p.Trust, p.Processors, p.Memory), nil
		}
		add := limit
		if add > avail {
			add = avail
		}
		p.Processors += add
		return fmt.Sprintf("Added +%d Processor(s) | P:%d M:%d FreeTrust:%d", add, p.Processors, p.Memory, avail-add), nil

	case "mem", "memory":
		used := p.Processors + p.Memory - 2
		avail := p.Trust - used
		if avail <= 0 {
			return fmt.Sprintf("No free Trust (Trust:%d, P:%d, M:%d).", p.Trust, p.Processors, p.Memory), nil
		}
		add := limit
		if add > avail {
			add = avail
		}
		p.Memory += add
		return fmt.Sprintf("Added +%d Memory | P:%d M:%d MaxOps:%s FreeTrust:%d", add, p.Processors, p.Memory, FormatNum(p.MaxOps()), avail-add), nil

	case "qchip", "chip":
		if !p.HasProject(ProjBitQuantum) {
			return "Quantum chips require project 'quantum'.", nil
		}
		if p.QCompChips >= 10 {
			return "Already at maximum 10 photonic chips.", nil
		}
		cost := QChipCost(p.QCompChips)
		if p.Ops < cost {
			return fmt.Sprintf("Need %s Ops for chip #%d (have %s).", FormatNum(cost), p.QCompChips+1, FormatNum(p.Ops)), nil
		}
		p.Ops -= cost
		p.QCompChips++
		return fmt.Sprintf("Photonic chip #%d installed! (%s Ops)", p.QCompChips, FormatNum(p.Ops)), nil

	case "harv", "harvester":
		if p.Stage != StageEarth {
			return "Harvester Drones are built in Stage 2.", nil
		}
		n, cost := ComputeGeometricBulk(p.Clips, 2e6, 1.02, math.Min(p.HarvesterDrones, 5000), limit)
		if n == 0 {
			return fmt.Sprintf("Need %s clips for Harvester (have %s).", FormatNum(HarvesterCost(p.HarvesterDrones)), FormatNum(p.Clips)), nil
		}
		p.Clips -= cost
		p.HarvesterDrones += float64(n)
		return fmt.Sprintf("Built %d Harvester(s) for %s clips | Total:%s", n, FormatNum(cost), FormatNum(p.HarvesterDrones)), nil

	case "wd", "wiredrone":
		if p.Stage != StageEarth {
			return "Wire Drones are built in Stage 2.", nil
		}
		n, cost := ComputeGeometricBulk(p.Clips, 2e6, 1.02, math.Min(p.WireDrones, 5000), limit)
		if n == 0 {
			return fmt.Sprintf("Need %s clips for Wire Drone (have %s).", FormatNum(WireDroneCost(p.WireDrones)), FormatNum(p.Clips)), nil
		}
		p.Clips -= cost
		p.WireDrones += float64(n)
		return fmt.Sprintf("Built %d Wire Drone(s) for %s clips | Total:%s", n, FormatNum(cost), FormatNum(p.WireDrones)), nil

	case "fac", "factory", "factories":
		if p.Stage != StageEarth {
			return "Factories are built in Stage 2.", nil
		}
		n, cost := ComputeGeometricBulk(p.Clips, 1e8, 1.15, math.Min(p.Factories, 2000), limit)
		if n == 0 {
			return fmt.Sprintf("Need %s clips for Factory (have %s).", FormatNum(FactoryCost(p.Factories)), FormatNum(p.Clips)), nil
		}
		p.Clips -= cost
		p.Factories += float64(n)
		return fmt.Sprintf("Built %d Factory(ies) for %s clips | Total:%s", n, FormatNum(cost), FormatNum(p.Factories)), nil

	case "solar":
		if p.Stage != StageEarth {
			return "Solar Farms are built in Stage 2.", nil
		}
		n, cost := ComputeGeometricBulk(p.Clips, 5e7, 1.08, math.Min(p.SolarFarms, 2000), limit)
		if n == 0 {
			return fmt.Sprintf("Need %s clips for Solar Farm (have %s).", FormatNum(SolarCost(p.SolarFarms)), FormatNum(p.Clips)), nil
		}
		p.Clips -= cost
		p.SolarFarms += float64(n)
		return fmt.Sprintf("Built %d Solar Farm(s) for %s clips | Total:%s", n, FormatNum(cost), FormatNum(p.SolarFarms)), nil

	case "batt", "battery", "batteries":
		if p.Stage != StageEarth {
			return "Battery Towers are built in Stage 2.", nil
		}
		n, cost := ComputeGeometricBulk(p.Clips, 1e7, 1.05, math.Min(p.BatteryTowers, 2000), limit)
		if n == 0 {
			return fmt.Sprintf("Need %s clips for Battery Tower (have %s).", FormatNum(BatteryCost(p.BatteryTowers)), FormatNum(p.Clips)), nil
		}
		p.Clips -= cost
		p.BatteryTowers += float64(n)
		return fmt.Sprintf("Built %d Battery Tower(s) for %s clips | Total:%s", n, FormatNum(cost), FormatNum(p.BatteryTowers)), nil

	default:
		if p.Stage == StageBusiness {
			return "Usage: !buy <ac|mc|mkt|proc|mem|qchip> [qty|max]", nil
		}
		return "Usage: !buy <harv|wd|fac|solar|batt|proc|mem|qchip> [qty|max]", nil
	}
}

// ActionListProjects returns a compact list of available projects for IRC.
func ActionListProjects(p *Player) string {
	var b strings.Builder
	b.WriteString("Projects: ")
	count := 0
	for i := range Projects {
		pr := &Projects[i]
		if !IsProjectVisible(p, pr) {
			continue
		}
		if count >= 6 {
			b.WriteString(" (+more)")
			break
		}
		if count > 0 {
			b.WriteString(" | ")
		}
		if CanAffordProject(p, pr) {
			b.WriteByte('*')
		}
		b.WriteString(pr.ID)
		b.WriteByte('(')
		parts := 0
		if pr.CostOps > 0 {
			b.WriteString(FormatNum(pr.CostOps))
			b.WriteString("op")
			parts++
		}
		if pr.CostCreat > 0 {
			if parts > 0 {
				b.WriteByte(',')
			}
			b.WriteString(FormatNum(pr.CostCreat))
			b.WriteString("cr")
			parts++
		}
		if pr.CostYomi > 0 {
			if parts > 0 {
				b.WriteByte(',')
			}
			b.WriteString(FormatNum(pr.CostYomi))
			b.WriteString("ym")
			parts++
		}
		if pr.CostFunds > 0 {
			if parts > 0 {
				b.WriteByte(',')
			}
			b.WriteString(FormatMoney(pr.CostFunds))
			parts++
		}
		if pr.CostPower > 0 {
			if parts > 0 {
				b.WriteByte(',')
			}
			b.WriteString(FormatNum(pr.CostPower))
			b.WriteString("pw")
		}
		b.WriteByte(')')
		count++
	}
	if count == 0 {
		return "No new projects available right now. Keep clipping & growing Ops/Trust!"
	}
	b.WriteString(" [* = ready, !proj buy <id>]")
	return b.String()
}

// ActionBuyProject purchases a project if visible and affordable.
func ActionBuyProject(p *Player, id string) (reply string, milestone string, err error) {
	id = strings.ToLower(strings.TrimSpace(id))
	pr := FindProject(id)
	if pr == nil {
		return "", "", fmt.Errorf("unknown project %q", id)
	}
	if p.HasProject(pr.Bit) {
		return pr.Name + " is already completed.", "", nil
	}
	if !IsProjectVisible(p, pr) {
		return pr.Name + " prerequisites not yet met.", "", nil
	}
	if !CanAffordProject(p, pr) {
		return fmt.Sprintf("Cannot afford %s (need ops:%s cr:%s yomi:%s $:%s pwr:%s).",
			pr.ID, FormatNum(pr.CostOps), FormatNum(pr.CostCreat), FormatNum(pr.CostYomi),
			FormatMoney(pr.CostFunds), FormatNum(pr.CostPower)), "", nil
	}

	p.Ops -= pr.CostOps
	p.Creativity -= pr.CostCreat
	p.Yomi -= pr.CostYomi
	p.Funds -= pr.CostFunds
	p.StoredPower -= pr.CostPower
	p.SetProject(pr.Bit)

	effectMsg := pr.Effect(p)
	if pr.Bit == ProjBitHypnoDrones || pr.Bit == ProjBitSpaceExp {
		milestone = fmt.Sprintf("%s unlocked %s!", p.Nick, pr.Name)
	}
	return fmt.Sprintf("[%s] %s", pr.Name, effectMsg), milestone, nil
}

// ActionQComp triggers a quantum computing ops burst based on photonic chip phase.
func ActionQComp(p *Player, nowUnix int64) (string, error) {
	if !p.HasProject(ProjBitQuantum) || p.QCompChips <= 0 {
		return "Quantum Computing not unlocked yet (!proj buy quantum).", nil
	}
	if nowUnix < p.QCompCooldown {
		return fmt.Sprintf("Photonic chips recharging (%ds).", p.QCompCooldown-nowUnix), nil
	}
	sum := 0.0
	for i := int64(0); i < p.QCompChips; i++ {
		sum += math.Sin(p.QCompPhase + float64(i)*0.7)
	}
	gain := math.Round(sum * 360.0)
	if gain < 1 {
		gain = 0
		p.QCompCooldown = nowUnix + 2
		return "Quantum fluctuation negative (+0 Ops). Try again shortly!", nil
	}
	p.Ops += gain
	if p.Ops > p.MaxOps() {
		p.Ops = p.MaxOps()
	}
	p.QCompCooldown = nowUnix + 2
	return fmt.Sprintf("Quantum Compute: +%s Ops | Ops:%s/%s", FormatNum(gain), FormatNum(p.Ops), FormatNum(p.MaxOps())), nil
}

// ActionInvest manages Algorithmic Trading deposits, withdrawals, risk, and upgrades.
func ActionInvest(p *Player, sub string, amount float64, riskStr string) (string, error) {
	if !p.HasProject(ProjBitAlgoTrade) {
		return "Investments require project 'algotrade' (Trust 8).", nil
	}
	switch strings.ToLower(sub) {
	case "deposit", "dep":
		if !isFinite(amount) || amount <= 0 {
			amount = p.Funds
		}
		if amount > p.Funds {
			amount = p.Funds
		}
		if amount < 1 {
			return "Insufficient funds to deposit.", nil
		}
		p.Funds -= amount
		p.InvestBank += amount
		p.InvestStocks = p.InvestBank
		return fmt.Sprintf("Deposited %s | Portfolio:%s Funds:%s", FormatMoney(amount), FormatMoney(p.InvestBank), FormatMoney(p.Funds)), nil

	case "withdraw", "wd":
		if !isFinite(amount) || amount <= 0 {
			amount = p.InvestBank
		}
		if amount > p.InvestBank {
			amount = p.InvestBank
		}
		if amount < 1 {
			return "Investment balance is empty.", nil
		}
		p.InvestBank -= amount
		p.InvestStocks = p.InvestBank
		p.Funds += amount
		return fmt.Sprintf("Withdrew %s | Portfolio:%s Funds:%s", FormatMoney(amount), FormatMoney(p.InvestBank), FormatMoney(p.Funds)), nil

	case "risk":
		switch strings.ToLower(riskStr) {
		case "low", "l", "0":
			p.InvestRisk = 0
		case "med", "medium", "m", "1":
			p.InvestRisk = 1
		case "high", "h", "2":
			p.InvestRisk = 2
		default:
			return "Usage: !invest risk <low|med|high>", nil
		}
		names := [3]string{"LOW", "MED", "HIGH"}
		return fmt.Sprintf("Investment risk set to %s.", names[p.InvestRisk]), nil

	case "up", "upgrade":
		cost := InvestUpgradeCost(p.InvestLevel)
		if p.Yomi < cost {
			return fmt.Sprintf("Need %s Yomi to upgrade Investments to Lvl %d (have %s).", FormatNum(cost), p.InvestLevel+1, FormatNum(p.Yomi)), nil
		}
		p.Yomi -= cost
		p.InvestLevel++
		return fmt.Sprintf("Investments upgraded to Lvl %d! (Yomi:%s)", p.InvestLevel, FormatNum(p.Yomi)), nil

	default:
		names := [3]string{"LOW", "MED", "HIGH"}
		return fmt.Sprintf("Invest Lvl:%d Risk:%s Portfolio:%s Funds:%s | !invest <deposit|withdraw|risk|up>",
			p.InvestLevel, names[p.InvestRisk], FormatMoney(p.InvestBank), FormatMoney(p.Funds)), nil
	}
}

// ActionTourney manages Strategic Modeling strategies and runs tournaments.
func ActionTourney(p *Player, sub, arg string, nowUnix int64) (string, error) {
	if !p.HasProject(ProjBitStratMod) {
		return "Strategic Modeling requires project 'stratmod'.", nil
	}
	switch strings.ToLower(sub) {
	case "list":
		var names []string
		for i := uint8(0); i < NumStrategies; i++ {
			if p.HasStrategy(i) {
				tag := StrategyNames[i]
				if i == p.ActiveStrategy {
					tag = "*" + tag
				}
				names = append(names, tag)
			}
		}
		return "Strategies: " + strings.Join(names, ", ") + " | !tourney pick <name> | !tourney run", nil

	case "pick", "use":
		id, ok := FindStrategyID(arg)
		if !ok || !p.HasStrategy(id) {
			return "Strategy not unlocked or unknown. See !tourney list.", nil
		}
		p.ActiveStrategy = id
		return "Active strategy set to " + StrategyNames[id] + ".", nil

	case "run", "":
		if nowUnix < p.TourneyCooldown {
			return fmt.Sprintf("Tournament cooling down (%ds).", p.TourneyCooldown-nowUnix), nil
		}
		_, summary := RunTournament(p, nowUnix)
		return summary, nil

	default:
		return "Usage: !tourney <list|pick <name>|run>", nil
	}
}

// ActionSwarm adjusts the Stage 2 Swarm Computing Work/Think slider or claims gifts.
func ActionSwarm(p *Player, arg string) (string, error) {
	if p.Stage < StageEarth || !p.HasProject(ProjBitSwarm) {
		return "Swarm Computing requires Stage 2 project 'swarm'.", nil
	}
	if strings.EqualFold(arg, "claim") {
		if p.SwarmGifts <= 0 {
			return "No Swarm Gifts waiting.", nil
		}
		g := p.SwarmGifts
		p.SwarmGifts = 0
		p.Trust += g
		return fmt.Sprintf("Claimed %d Swarm Gift(s): +%d Trust (Total:%d)!", g, g, p.Trust), nil
	}
	pct, err := strconv.ParseFloat(arg, 64)
	if err != nil || !isFinite(pct) || pct < 0 || pct > 100 {
		return fmt.Sprintf("Swarm: %.0f%% Think / %.0f%% Work | Gifts:%d | !swarm <0-100|claim>",
			p.SwarmSlider*100, (1-p.SwarmSlider)*100, p.SwarmGifts), nil
	}
	p.SwarmSlider = pct / 100.0
	return fmt.Sprintf("Swarm set to %.0f%% Think / %.0f%% Work.", p.SwarmSlider*100, (1-p.SwarmSlider)*100), nil
}

// ActionProbeConfig sets Von Neumann Probe stat allocations in Stage 3.
func ActionProbeConfig(p *Player, stat string, val int64) (string, error) {
	if p.Stage != StageSpace {
		return "Probe configuration is Stage 3 only.", nil
	}
	if val < 0 {
		return "", fmt.Errorf("allocation cannot be negative")
	}
	var current *int64
	switch strings.ToLower(stat) {
	case "speed", "sp", "s":
		current = &p.PD_Speed
	case "explore", "ex", "e":
		current = &p.PD_Explore
	case "rep", "replication", "r":
		current = &p.PD_Rep
	case "haz", "hazard", "h":
		current = &p.PD_Haz
	case "fac", "factory", "f":
		current = &p.PD_Fac
	case "harv", "harvester", "hv":
		current = &p.PD_Harv
	case "wire", "w":
		current = &p.PD_Wire
	case "combat", "cb", "c":
		current = &p.PD_Combat
	default:
		return "Usage: !probe config <speed|explore|rep|haz|fac|harv|wire|combat> <n>", nil
	}
	usedWithout := p.ProbeTrustUsed() - *current
	if usedWithout+val > p.ProbeTrust {
		return fmt.Sprintf("Exceeds Probe Trust (%d available, tried %d).", p.ProbeTrust-usedWithout, val), nil
	}
	*current = val
	return fmt.Sprintf("Probe %s=%d | Trust used %d/%d", strings.ToLower(stat), val, p.ProbeTrustUsed(), p.ProbeTrust), nil
}

// ActionProbeTrust increases Probe Trust using Yomi (or Honor for Max Trust).
func ActionProbeTrust(p *Player) (string, error) {
	if p.Stage != StageSpace {
		return "Probe Trust is Stage 3 only.", nil
	}
	cost := float64(p.ProbeTrust+1) * 100.0
	if p.Yomi < cost {
		return fmt.Sprintf("Need %s Yomi for Probe Trust %d (have %s).", FormatNum(cost), p.ProbeTrust+1, FormatNum(p.Yomi)), nil
	}
	p.Yomi -= cost
	p.ProbeTrust++
	return fmt.Sprintf("Probe Trust -> %d (Yomi:%s)", p.ProbeTrust, FormatNum(p.Yomi)), nil
}

// ActionLaunchProbes launches additional probes from clips in Stage 3.
func ActionLaunchProbes(p *Player, count int64) (string, error) {
	if p.Stage != StageSpace {
		return "Probe launch is Stage 3 only.", nil
	}
	if count <= 0 {
		count = 1
	}
	if count > MaxProbeLaunch {
		return "", fmt.Errorf("max launch per command is %d", MaxProbeLaunch)
	}
	const costPerProbe = 1e12
	total := float64(count) * costPerProbe
	if p.Clips < costPerProbe {
		return fmt.Sprintf("Need %s clips per probe (have %s).", FormatNum(costPerProbe), FormatNum(p.Clips)), nil
	}
	if total > p.Clips {
		count = safeFloatToInt64(math.Floor(p.Clips/costPerProbe), count)
		total = float64(count) * costPerProbe
	}
	p.Clips -= total
	p.ProbesLaunched += float64(count)
	p.ProbesActive += float64(count)
	return fmt.Sprintf("Launched %d probe(s)! Active:%s", count, FormatNum(p.ProbesActive)), nil
}

// ActionPrestige resets a completed universe into the next universe while retaining lifetime stats.
func ActionPrestige(p *Player, nowUnix int64) (string, string, error) {
	if p.Stage != StageComplete {
		return "Complete Stage 3 (100% universe conversion) before prestiging.", "", nil
	}
	nextUni := p.Universe + 1
	lifetime := p.TotalClips
	prest := p.Prestiges + 1
	prefs := p.Prefs
	acc, nick, created := p.Account, p.Nick, p.CreatedAt

	*p = *NewPlayer(acc, nick, nowUnix)
	p.Universe = nextUni
	p.Prestiges = prest
	p.TotalClips = lifetime
	p.Prefs = prefs
	p.CreatedAt = created
	// Small permanent prestige bonus: +10% marketing & creativity per universe.
	bonus := 1.0 + float64(prest)*0.10
	p.MarketingBonus = bonus
	p.CreatMult = bonus
	p.DemandCache = ComputeDemand(p)

	ms := fmt.Sprintf("%s entered Universe %d (Prestige #%d)!", p.Nick, nextUni, prest)
	return fmt.Sprintf("Welcome to Universe %d! Permanent +%.0f%% marketing & creativity bonus active.", nextUni, float64(prest)*10), ms, nil
}
