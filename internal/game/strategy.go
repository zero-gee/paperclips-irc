package game

import (
	"fmt"
	"strings"
)

// PD payoff matrix (row player payoff vs col player choice: 0=A cooperate, 1=B defect).
// Authentic Universal Paperclips style balanced matrix (scaled by randomized round weights).
type pdMatrix struct {
	aa, ab, ba, bb int
}

func randomMatrix(p *Player) pdMatrix {
	// Keep cooperation attractive yet defect tempting.
	aa := 3 + int(p.NextRNG()*8)
	bb := 1 + int(p.NextRNG()*4)
	ba := aa + 1 + int(p.NextRNG()*5)
	ab := int(p.NextRNG() * float64(bb))
	return pdMatrix{aa: aa, ab: ab, ba: ba, bb: bb}
}

func chooseMove(p *Player, strat uint8, round int, myLast, oppLast int, m pdMatrix) int {
	switch strat {
	case StratA100:
		return 0
	case StratB100:
		return 1
	case StratGreedy:
		if m.aa+m.ab >= m.ba+m.bb {
			return 0
		}
		return 1
	case StratGenerous:
		if m.aa >= m.bb && m.ab >= m.ba-2 {
			return 0
		}
		if p.NextRNG() < 0.7 {
			return 0
		}
		return 1
	case StratMinimax:
		minA := min(m.aa, m.ab)
		minB := min(m.ba, m.bb)
		if minA >= minB {
			return 0
		}
		return 1
	case StratTitForTat:
		if round == 0 {
			return 0
		}
		return oppLast
	case StratBeatLast:
		if round == 0 {
			return 0
		}
		if oppLast == 0 {
			if m.aa >= m.ba {
				return 0
			}
			return 1
		}
		if m.ab >= m.bb {
			return 0
		}
		return 1
	default: // StratRandom
		if p.NextRNG() < 0.5 {
			return 0
		}
		return 1
	}
}

// RunTournament executes a round-robin Prisoner's Dilemma tournament over all
// unlocked strategies using the player's deterministic PRNG (zero global lock contention).
func RunTournament(p *Player, nowUnix int64) (yomiEarned float64, summary string) {
	var unlocked [NumStrategies]uint8
	n := 0
	for i := uint8(0); i < NumStrategies; i++ {
		if p.HasStrategy(i) {
			unlocked[n] = i
			n++
		}
	}
	if n == 0 {
		unlocked[0] = StratRandom
		n = 1
	}

	var scores [NumStrategies]int
	m := randomMatrix(p)
	const rounds = 10

	for i := 0; i < n; i++ {
		si := unlocked[i]
		for j := i; j < n; j++ {
			sj := unlocked[j]
			lastI, lastJ := 0, 0
			for r := 0; r < rounds; r++ {
				mi := chooseMove(p, si, r, lastI, lastJ, m)
				mj := chooseMove(p, sj, r, lastJ, lastI, m)
				var pi, pj int
				switch {
				case mi == 0 && mj == 0:
					pi, pj = m.aa, m.aa
				case mi == 0 && mj == 1:
					pi, pj = m.ab, m.ba
				case mi == 1 && mj == 0:
					pi, pj = m.ba, m.ab
				default:
					pi, pj = m.bb, m.bb
				}
				scores[si] += pi
				if i != j {
					scores[sj] += pj
				}
				lastI, lastJ = mi, mj
			}
		}
	}

	// Determine winner and player's placement.
	picked := p.ActiveStrategy
	bestStrat := unlocked[0]
	bestScore := scores[bestStrat]
	pickedRank := 1
	pickedScore := scores[picked]

	for i := 0; i < n; i++ {
		s := unlocked[i]
		if scores[s] > bestScore {
			bestScore = scores[s]
			bestStrat = s
		}
		if scores[s] > pickedScore {
			pickedRank++
		}
	}

	// Award Yomi scaled by score and bonus for picking the winning strategy.
	yomiEarned = float64(pickedScore)
	if picked == bestStrat {
		yomiEarned *= 1.5
		if p.HasProject(ProjBitThomy) {
			yomiEarned *= 2.0
		}
	} else if pickedRank <= 2 {
		yomiEarned *= 1.15
	}
	if p.HasProject(ProjBitStratAll) {
		yomiEarned *= 1.25
	}

	p.Yomi += yomiEarned
	p.TourneyCooldown = nowUnix + 15
	summary = fmt.Sprintf("Tourney done! Winner:%s(%d) | Your %s:#%d(%d) -> +%s Yomi (Total:%s)",
		StrategyNames[bestStrat], bestScore, StrategyNames[picked], pickedRank, pickedScore,
		FormatNum(yomiEarned), FormatNum(p.Yomi))
	return yomiEarned, summary
}

// FindStrategyID maps a case-insensitive strategy name to its ID.
func FindStrategyID(name string) (uint8, bool) {
	upper := strings.ToUpper(strings.TrimSpace(name))
	for i := uint8(0); i < NumStrategies; i++ {
		if StrategyNames[i] == upper {
			return i, true
		}
	}
	// Friendly aliases
	switch upper {
	case "TFT":
		return StratTitForTat, true
	case "RAND":
		return StratRandom, true
	case "GEN":
		return StratGenerous, true
	case "BL":
		return StratBeatLast, true
	}
	return 0, false
}
