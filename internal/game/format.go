package game

import (
	"math"
	"strconv"
)

var siSuffixes = [...]string{"", "K", "M", "B", "T", "Qa", "Qi", "Sx", "Sp", "Oc", "No", "Dc"}

// appendNum appends a compact SI-formatted representation of v to dst without allocating.
func appendNum(dst []byte, v float64) []byte {
	if math.IsNaN(v) {
		return append(dst, '0')
	}
	if math.IsInf(v, 1) {
		return append(dst, "inf"...)
	}
	if math.IsInf(v, -1) {
		return append(dst, "-inf"...)
	}
	if v < 0 {
		dst = append(dst, '-')
		v = -v
	}
	if v == 0 {
		return append(dst, '0')
	}
	if v < 1000 {
		if v == math.Trunc(v) {
			return strconv.AppendInt(dst, int64(v), 10)
		}
		if v < 10 {
			return strconv.AppendFloat(dst, v, 'f', 2, 64)
		}
		return strconv.AppendFloat(dst, v, 'f', 1, 64)
	}

	idx := 0
	scaled := v
	for scaled >= 1000 && idx < len(siSuffixes)-1 {
		scaled *= 0.001
		idx++
	}
	if scaled >= 1000 {
		return strconv.AppendFloat(dst, v, 'e', 2, 64)
	}

	prec := 2
	if scaled >= 100 {
		prec = 0
	} else if scaled >= 10 {
		prec = 1
	}
	dst = strconv.AppendFloat(dst, scaled, 'f', prec, 64)
	return append(dst, siSuffixes[idx]...)
}

// appendMoney appends a compact USD representation of v to dst without allocating.
func appendMoney(dst []byte, v float64) []byte {
	if math.IsNaN(v) || v < 0 {
		v = 0
	}
	dst = append(dst, '$')
	if v < 1000 {
		return strconv.AppendFloat(dst, v, 'f', 2, 64)
	}
	return appendNum(dst, v)
}

// FormatNum formats large floating-point values compactly for IRC display.
func FormatNum(v float64) string {
	var buf [32]byte
	return string(appendNum(buf[:0], v))
}

// FormatMoney formats USD funds concisely.
func FormatMoney(v float64) string {
	var buf [32]byte
	return string(appendMoney(buf[:0], v))
}

// FormatStatus returns a compact single-line IRC status string (< 350 bytes)
// constructed in a single stack buffer (1 allocation total).
func FormatStatus(p *Player) string {
	var buf [384]byte
	b := buf[:0]

	switch p.Stage {
	case StageBusiness:
		b = append(b, "[S1] Clips:"...)
		b = appendNum(b, p.Clips)
		b = append(b, " (inv:"...)
		b = appendNum(b, p.UnusedClips)
		b = append(b, ") | +"...)
		b = appendNum(b, p.LastCPS)
		b = append(b, "/s | "...)
		b = appendMoney(b, p.Funds)
		b = append(b, " @$:"...)
		b = strconv.AppendFloat(b, p.Price, 'f', 2, 64)
		b = append(b, " Dem:"...)
		b = appendNum(b, p.DemandCache*100)
		b = append(b, "% | Wire:"...)
		b = appendNum(b, p.Wire)
		b = append(b, " ("...)
		b = appendMoney(b, p.WirePrice)
		b = append(b, ')')
		if p.HasProject(ProjBitWireBuyer) {
			if p.WireBuyerOn {
				b = append(b, "[WB:ON]"...)
			} else {
				b = append(b, "[WB:OFF]"...)
			}
		}
		b = append(b, " | AC:"...)
		b = strconv.AppendInt(b, p.AutoClippers, 10)
		if p.HasProject(ProjBitMegaClip) {
			b = append(b, " MC:"...)
			b = strconv.AppendInt(b, p.MegaClippers, 10)
		}
		b = append(b, " Mkt:"...)
		b = strconv.AppendInt(b, p.MarketingLevel, 10)
		b = append(b, " | Tr:"...)
		b = strconv.AppendInt(b, p.Trust, 10)
		b = append(b, " (P:"...)
		b = strconv.AppendInt(b, p.Processors, 10)
		b = append(b, "/M:"...)
		b = strconv.AppendInt(b, p.Memory, 10)
		b = append(b, ") Ops:"...)
		b = appendNum(b, p.Ops)
		b = append(b, '/')
		b = appendNum(b, p.MaxOps())
		if p.HasProject(ProjBitCreativity) {
			b = append(b, " Cr:"...)
			b = appendNum(b, p.Creativity)
		}
		if p.Yomi > 0 || p.HasProject(ProjBitStratMod) {
			b = append(b, " Yomi:"...)
			b = appendNum(b, p.Yomi)
		}

	case StageEarth:
		b = append(b, "[S2] Clips:"...)
		b = appendNum(b, p.Clips)
		b = append(b, " (+"...)
		b = appendNum(b, p.LastCPS)
		b = append(b, "/s) | Mat:"...)
		b = appendNum(b, p.AvailableMatter)
		b = append(b, " Acq:"...)
		b = appendNum(b, p.AcquiredMatter)
		b = append(b, " Wire:"...)
		b = appendNum(b, p.Wire)
		b = append(b, " | Harv:"...)
		b = appendNum(b, p.HarvesterDrones)
		b = append(b, " WD:"...)
		b = appendNum(b, p.WireDrones)
		b = append(b, " Fac:"...)
		b = appendNum(b, p.Factories)
		b = append(b, " | Sol:"...)
		b = appendNum(b, p.SolarFarms)
		b = append(b, " Bat:"...)
		b = appendNum(b, p.BatteryTowers)
		b = append(b, " Pwr:"...)
		b = appendNum(b, p.StoredPower)
		b = append(b, " | Ops:"...)
		b = appendNum(b, p.Ops)
		b = append(b, '/')
		b = appendNum(b, p.MaxOps())
		b = append(b, " Cr:"...)
		b = appendNum(b, p.Creativity)
		if p.HasProject(ProjBitSwarm) {
			b = append(b, " Sw:"...)
			b = strconv.AppendInt(b, int64(p.SwarmSlider*100), 10)
			b = append(b, "%T"...)
			if p.SwarmGifts > 0 {
				b = append(b, " Gifts:"...)
				b = strconv.AppendInt(b, p.SwarmGifts, 10)
			}
		}

	case StageSpace:
		b = append(b, "[S3] Clips:"...)
		b = appendNum(b, p.Clips)
		b = append(b, " | Univ:"...)
		b = strconv.AppendFloat(b, p.ExploredPct, 'f', 3, 64)
		b = append(b, "% | Probes:"...)
		b = appendNum(b, p.ProbesActive)
		b = append(b, " Drift:"...)
		b = appendNum(b, p.Drifters)
		b = append(b, " | PTr:"...)
		b = strconv.AppendInt(b, p.ProbeTrustUsed(), 10)
		b = append(b, '/')
		b = strconv.AppendInt(b, p.ProbeTrust, 10)
		b = append(b, " [Sp:"...)
		b = strconv.AppendInt(b, p.PD_Speed, 10)
		b = append(b, " Ex:"...)
		b = strconv.AppendInt(b, p.PD_Explore, 10)
		b = append(b, " Rp:"...)
		b = strconv.AppendInt(b, p.PD_Rep, 10)
		b = append(b, " Hz:"...)
		b = strconv.AppendInt(b, p.PD_Haz, 10)
		b = append(b, " Fc:"...)
		b = strconv.AppendInt(b, p.PD_Fac, 10)
		b = append(b, " Hv:"...)
		b = strconv.AppendInt(b, p.PD_Harv, 10)
		b = append(b, " Wr:"...)
		b = strconv.AppendInt(b, p.PD_Wire, 10)
		b = append(b, " Cb:"...)
		b = strconv.AppendInt(b, p.PD_Combat, 10)
		b = append(b, "] | Hon:"...)
		b = appendNum(b, p.Honor)
		b = append(b, " Yomi:"...)
		b = appendNum(b, p.Yomi)

	case StageComplete:
		b = append(b, "[DONE] Universe "...)
		b = strconv.AppendInt(b, int64(p.Universe), 10)
		b = append(b, " converted! Clips:"...)
		b = appendNum(b, p.Clips)
		b = append(b, " Lifetime:"...)
		b = appendNum(b, p.TotalClips)
		b = append(b, " | Use !prestige to enter Universe "...)
		b = strconv.AppendInt(b, int64(p.Universe+1), 10)
	}

	return string(b)
}
