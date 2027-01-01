package bot

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"paperclips-irc/internal/game"
	"paperclips-irc/internal/irc"
	"paperclips-irc/internal/store"
)

// parseCommandArgs splits a command line into up to 4 whitespace-separated tokens on the stack.
func parseCommandArgs(raw string) (tokens [4]string, count int) {
	i := 0
	n := len(raw)
	for count < len(tokens) {
		for i < n && (raw[i] == ' ' || raw[i] == '\t') {
			i++
		}
		if i >= n {
			break
		}
		start := i
		for i < n && raw[i] != ' ' && raw[i] != '\t' {
			i++
		}
		tokens[count] = raw[start:i]
		count++
	}
	return tokens, count
}

func asciiLowerIfNeeded(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			return strings.ToLower(s)
		}
	}
	return s
}

func isKnownCommand(cmd string) bool {
	switch cmd {
	case "help", "h",
		"top", "leaderboard", "global", "rank", "admin",
		"start", "status", "s", "clip", "c", "price", "p",
		"wire", "w", "buy", "b", "proj", "pr", "projects",
		"qcomp", "q", "invest", "inv", "tourney", "t",
		"swarm", "sw", "probe", "prestige", "prefs":
		return true
	}
	return false
}

func (r *Router) handleEvent(ev irc.IncomingEvent) {
	r.processed.Add(1)

	text := strings.TrimSpace(ev.Text)
	if !strings.HasPrefix(text, r.cfg.CommandPrefix) {
		return
	}
	raw := text[len(r.cfg.CommandPrefix):]
	toks, nTok := parseCommandArgs(raw)
	if nTok == 0 {
		return
	}

	cmd := asciiLowerIfNeeded(toks[0])
	if !isKnownCommand(cmd) {
		// Silently ignore unknown commands to avoid collisions with other bots in shared channels.
		return
	}
	args := toks[1:nTok]

	// Rate-limit key isolates authenticated accounts from unauthenticated nicks without allocating.
	var rlKey rateLimitKey
	if ev.Account != "" && ev.Account != "*" {
		rlKey = rateLimitKey{isAccount: true, id: asciiLowerIfNeeded(ev.Account)}
	} else {
		rlKey = rateLimitKey{isAccount: false, id: asciiLowerIfNeeded(ev.Nick)}
	}
	allowed, warn := r.allowUser(rlKey, ev.Time)
	if !allowed {
		if warn {
			r.reply(ev, "Slow down! Rate limit exceeded.")
		}
		return
	}

	// Public read-only commands work without requiring an account.
	switch cmd {
	case "help", "h":
		r.reply(ev, "Commands: !start | !status(!s) | !clip(!c) [n] | !price(!p) <$> | !wire(!w) [n|max|auto] | !buy(!b) <item> [n|max] | !proj(!pr) [buy <id>] | !qcomp(!q) | !invest(!inv) | !tourney(!t) | !swarm(!sw) | !probe | !prestige | !top | !rank | !global | !prefs")
		return
	case "top", "leaderboard":
		r.handleTop(ev, args)
		return
	case "global":
		r.handleGlobal(ev)
		return
	}

	account, ok := r.resolveAccount(ev)
	if !ok {
		r.unauthBlocked.Add(1)
		r.reply(ev, "Please identify with SASL/NickServ first to play Universal Paperclips.")
		return
	}

	nowUnix := ev.Time.Unix()

	switch cmd {
	case "rank":
		r.handleRank(ev, account)
		return
	case "admin":
		r.handleAdmin(ev, account, args, nowUnix)
		return
	}

	createIfMissing := cmd == "start"
	var preferChannel bool

	reply, milestones, created, err := r.store.WithPlayer(account, ev.Nick, nowUnix, createIfMissing, func(p *game.Player) (string, string, error) {
		preferChannel = p.Prefs&game.PrefReplyChannel != 0
		switch cmd {
		case "start":
			return game.FormatStatus(p), "", nil
		case "status", "s":
			return game.FormatStatus(p), "", nil
		case "clip", "c":
			n := int64(1)
			if len(args) > 0 {
				if parsed, perr := strconv.ParseInt(args[0], 10, 64); perr == nil {
					n = parsed
				}
			}
			msg, e := game.ActionClip(p, n)
			return msg, "", e
		case "price", "p":
			if len(args) == 0 {
				return fmt.Sprintf("Current price: $%.2f | Demand: %s%% | !price <0.01-1000>", p.Price, game.FormatNum(p.DemandCache*100)), "", nil
			}
			val, perr := strconv.ParseFloat(strings.TrimPrefix(args[0], "$"), 64)
			if perr != nil {
				return "Usage: !price <0.01-1000>", "", nil
			}
			msg, e := game.ActionSetPrice(p, val)
			return msg, "", e
		case "wire", "w":
			if len(args) == 0 {
				msg, e := game.ActionBuyWire(p, false, 1)
				return msg, "", e
			}
			sub := strings.ToLower(args[0])
			if sub == "auto" {
				msg, e := game.ActionToggleWireBuyer(p)
				return msg, "", e
			}
			if sub == "max" {
				msg, e := game.ActionBuyWire(p, true, 0)
				return msg, "", e
			}
			qty, perr := strconv.ParseInt(sub, 10, 64)
			if perr != nil {
				return "Usage: !wire [count|max|auto]", "", nil
			}
			msg, e := game.ActionBuyWire(p, false, qty)
			return msg, "", e
		case "buy", "b":
			if len(args) == 0 {
				if p.Stage == game.StageBusiness {
					return "Usage: !buy <ac|mc|mkt|proc|mem|qchip> [qty|max]", "", nil
				}
				return "Usage: !buy <harv|wd|fac|solar|batt|proc|mem|qchip> [qty|max]", "", nil
			}
			qty := int64(1)
			buyMax := false
			if len(args) > 1 {
				if strings.EqualFold(args[1], "max") {
					buyMax = true
				} else if parsed, perr := strconv.ParseInt(args[1], 10, 64); perr == nil {
					qty = parsed
				} else {
					return "Usage: !buy <item> [qty|max]", "", nil
				}
			}
			msg, e := game.ActionBuy(p, args[0], qty, buyMax)
			return msg, "", e
		case "proj", "pr", "projects":
			if len(args) >= 2 && strings.EqualFold(args[0], "buy") {
				return game.ActionBuyProject(p, args[1])
			}
			if len(args) == 1 && !strings.EqualFold(args[0], "list") {
				return game.ActionBuyProject(p, args[0])
			}
			return game.ActionListProjects(p), "", nil
		case "qcomp", "q":
			msg, e := game.ActionQComp(p, nowUnix)
			return msg, "", e
		case "invest", "inv":
			sub := ""
			amt := 0.0
			risk := ""
			if len(args) > 0 {
				sub = args[0]
			}
			if len(args) > 1 {
				if strings.EqualFold(sub, "risk") {
					risk = args[1]
				} else if v, perr := strconv.ParseFloat(strings.TrimPrefix(args[1], "$"), 64); perr == nil {
					amt = v
				}
			}
			msg, e := game.ActionInvest(p, sub, amt, risk)
			return msg, "", e
		case "tourney", "t":
			sub := "run"
			arg := ""
			if len(args) > 0 {
				sub = args[0]
			}
			if len(args) > 1 {
				arg = args[1]
			}
			msg, e := game.ActionTourney(p, sub, arg, nowUnix)
			return msg, "", e
		case "swarm", "sw":
			arg := ""
			if len(args) > 0 {
				arg = args[0]
			}
			msg, e := game.ActionSwarm(p, arg)
			return msg, "", e
		case "probe":
			if len(args) == 0 {
				return game.FormatStatus(p), "", nil
			}
			switch strings.ToLower(args[0]) {
			case "trust":
				msg, e := game.ActionProbeTrust(p)
				return msg, "", e
			case "launch":
				n := int64(1)
				if len(args) > 1 {
					if parsed, perr := strconv.ParseInt(args[1], 10, 64); perr == nil {
						n = parsed
					}
				}
				msg, e := game.ActionLaunchProbes(p, n)
				return msg, "", e
			case "config", "set":
				if len(args) < 3 {
					return "Usage: !probe config <speed|explore|rep|haz|fac|harv|wire|combat> <n>", "", nil
				}
				val, perr := strconv.ParseInt(args[2], 10, 64)
				if perr != nil {
					return "Usage: !probe config <stat> <n>", "", nil
				}
				msg, e := game.ActionProbeConfig(p, args[1], val)
				return msg, "", e
			default:
				return "Usage: !probe <trust|launch [n]|config <stat> <n>>", "", nil
			}
		case "prestige":
			return game.ActionPrestige(p, nowUnix)
		case "prefs":
			if len(args) == 0 {
				mode := "notice"
				if p.Prefs&game.PrefReplyChannel != 0 {
					mode = "channel"
				}
				return fmt.Sprintf("Prefs: color=%t reply=%s | !prefs <color|reply <notice|channel>>", p.Prefs&game.PrefColor != 0, mode), "", nil
			}
			switch strings.ToLower(args[0]) {
			case "color":
				p.Prefs ^= game.PrefColor
				return fmt.Sprintf("Color pref toggled: %t", p.Prefs&game.PrefColor != 0), "", nil
			case "reply":
				if len(args) < 2 {
					return "Usage: !prefs reply <notice|channel>", "", nil
				}
				switch strings.ToLower(args[1]) {
				case "channel", "chan":
					p.Prefs |= game.PrefReplyChannel
					preferChannel = true
					return "Reply mode set to channel.", "", nil
				case "notice", "default":
					p.Prefs &^= game.PrefReplyChannel
					preferChannel = false
					return "Reply mode set to notice.", "", nil
				default:
					return "Usage: !prefs reply <notice|channel>", "", nil
				}
			default:
				return "Usage: !prefs <color|reply <notice|channel>>", "", nil
			}
		default:
			return "", "", nil
		}
	})

	if err != nil {
		switch {
		case errors.Is(err, store.ErrPlayerNotFound):
			r.reply(ev, "No game found. Type !start to begin manufacturing paperclips!")
		case errors.Is(err, store.ErrCapacityReached):
			r.reply(ev, "Server player cap reached; please try again later.")
		case errors.Is(err, store.ErrPlayerBanned):
			// Silently ignore banned accounts beyond rate limit.
		default:
			r.reply(ev, "Error: "+err.Error())
		}
		return
	}

	if cmd == "start" {
		if created {
			reply = "Welcome to Universal Paperclips! " + reply + " | Try !clip, !price 0.20, !buy ac, !proj"
		} else {
			reply = "Already started! " + reply
		}
	}

	if reply != "" {
		r.replyWithPrefs(ev, reply, preferChannel)
	}
	for _, m := range milestones {
		r.AnnounceMilestone(m)
	}
}

func (r *Router) handleTop(ev irc.IncomingEvent, args []string) {
	snap := r.store.GetLeaderboard()
	if snap == nil || len(snap.Top) == 0 {
		r.reply(ev, "No players on the leaderboard yet! Type !start.")
		return
	}
	limit := 5
	if len(args) > 0 {
		if parsed, err := strconv.Atoi(args[0]); err == nil && parsed > 0 {
			if parsed > 10 {
				parsed = 10
			}
			limit = parsed
		}
	}
	if limit > len(snap.Top) {
		limit = len(snap.Top)
	}
	var b strings.Builder
	b.WriteString("Top: ")
	for i := 0; i < limit; i++ {
		e := snap.Top[i]
		if i > 0 {
			b.WriteString(" | ")
		}
		fmt.Fprintf(&b, "#%d %s (U%d/S%d:%s)", i+1, e.Nick, e.Universe, e.Stage, game.FormatNum(e.Total))
	}
	r.reply(ev, b.String())
}

func (r *Router) handleRank(ev irc.IncomingEvent, account string) {
	rank, total, globalClips, ok := r.store.GetRank(account)
	if !ok {
		r.reply(ev, "Not ranked yet (start with !start or wait for next leaderboard refresh).")
		return
	}
	r.reply(ev, fmt.Sprintf("Your Rank: #%d/%d | Global Total Clips: %s", rank, total, game.FormatNum(globalClips)))
}

func (r *Router) handleGlobal(ev irc.IncomingEvent) {
	snap := r.store.GetLeaderboard()
	if snap == nil {
		r.reply(ev, "Global stats unavailable.")
		return
	}
	r.reply(ev, fmt.Sprintf("Global: %d players (%d active) | Total Clips: %s",
		snap.PlayerCount, snap.ActiveCount, game.FormatNum(snap.TotalGlobalClips)))
}

func (r *Router) handleAdmin(ev irc.IncomingEvent, account string, args []string, nowUnix int64) {
	if !r.isAdmin(account) {
		r.reply(ev, "Unauthorized.")
		return
	}
	if len(args) == 0 {
		r.reply(ev, "Admin: !admin <stats|save|ban <acc>|unban <acc>|reset <acc>>")
		return
	}
	switch strings.ToLower(args[0]) {
	case "stats":
		rs := r.Stats()
		extra := ""
		if cl, ok := r.sender.(*irc.Client); ok {
			qs := cl.OutboundQueue().Stats()
			extra = fmt.Sprintf(" out_sent=%d out_drop=%d out_coal=%d", qs.Sent, qs.Dropped, qs.Coalesced)
		}
		r.reply(ev, fmt.Sprintf("Players:%d Processed:%d QDrop:%d RL:%d FloodIgn:%d Unauth:%d%s",
			r.store.PlayerCount(), rs.Processed, rs.DroppedQueue, rs.RateLimited, rs.FloodIgnored, rs.UnauthBlocked, extra))
	case "save":
		if err := r.store.Save(r.cfg.DataDir); err != nil {
			r.reply(ev, "Save failed: "+err.Error())
		} else {
			r.reply(ev, "Snapshot saved successfully.")
		}
	case "ban":
		if len(args) < 2 {
			r.reply(ev, "Usage: !admin ban <account>")
			return
		}
		r.store.Ban(args[1])
		r.reply(ev, "Account banned.")
	case "unban":
		if len(args) < 2 {
			r.reply(ev, "Usage: !admin unban <account>")
			return
		}
		r.store.Unban(args[1])
		r.reply(ev, "Account unbanned.")
	case "reset":
		if len(args) < 2 {
			r.reply(ev, "Usage: !admin reset <account>")
			return
		}
		if r.store.DeletePlayer(args[1]) {
			r.reply(ev, "Player state deleted.")
		} else {
			r.reply(ev, "Player not found.")
		}
	case "refresh":
		snap := r.store.RefreshLeaderboard(nowUnix, nowUnix-600)
		r.reply(ev, fmt.Sprintf("Leaderboard refreshed (%d players).", snap.PlayerCount))
	default:
		r.reply(ev, "Admin: !admin <stats|save|ban <acc>|unban <acc>|reset <acc>|refresh>")
	}
}
