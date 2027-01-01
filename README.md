# Universal Paperclips IRCv3 Bot (`paperclips-irc`)

A lightweight, zero-dependency Go (`go 1.24`) IRCv3 bot that administers a modernized 3-stage **Universal Paperclips** game for up to **5,000 players**, connecting securely over **TLS 1.2+ and SASL PLAIN**.

## Quick Start

```bash
go build -o paperclips-bot ./cmd/paperclips-bot
cp config.example.json config.json
# Edit config.json with your server, nick, channels, and admin_accounts
export IRC_SASL_PASSWORD='your-secret-password'
./paperclips-bot -config config.json
```

Alternatively, point `sasl_password_file` to a file with `chmod 600` permissions. The bot refuses to read password files with group/world access bits and never accepts passwords as CLI flags or prints them to logs.

## Architecture & Security Highlights

- **Zero external dependencies** — pure Go 1.24 standard library.
- **IRCv3 + SASL PLAIN**: TLS 1.2+ minimum, `CAP LS 302` multi-line negotiation, RFC 4616 chunked `AUTHENTICATE PLAIN` (including `+` terminator on 400-byte multiples), strict fail-closed abort if SASL is missing, NAKed, failed, or timed out.
- **Injection & Flood Defense**: Strict CR/LF/NUL/CTCP stripping on outbound lines, RFC 1459 512-byte line splitting with prefix headroom, hard 8192-byte inbound line cap, secret redaction in logs, anti-loop (`NOTICE`/self-ignore), silent CTCP ignore, per-user token bucket + 30s flood-ignore.
- **5,000-Player Scalability**: 64-shard `ShardedStore` with compact map-free/slice-free `Player` structs, lock-free `atomic.Pointer` leaderboard snapshots, bounded worker pool, O(1) geometric bulk-buy math, and CRC32-verified atomic gzipped snapshot persistence with automatic `.bak` recovery.

## Game Commands

| Command | Stage | Description |
|---|---|---|
| `!start` | All | Register and begin a new game |
| `!status` / `!s` | All | Show compact single-line status |
| `!clip` / `!c [n]` | S1 | Manually produce paperclips |
| `!price` / `!p [$]` | S1 | Set selling price ($0.01–$1000) |
| `!wire` / `!w [n\|max\|auto]` | S1 | Buy wire spools or toggle WireBuyer |
| `!buy` / `!b <item> [n\|max]` | S1/S2 | Buy `ac`, `mc`, `mkt`, `proc`, `mem`, `qchip`, `harv`, `wd`, `fac`, `solar`, `batt` |
| `!proj` / `!pr [buy <id>]` | All | List or purchase projects |
| `!qcomp` / `!q` | All | Trigger quantum computing burst |
| `!invest` / `!inv` | S1 | `deposit`, `withdraw`, `risk <low\|med\|high>`, `up` |
| `!tourney` / `!t` | All | `list`, `pick <strategy>`, `run` |
| `!swarm` / `!sw <0-100\|claim>` | S2/S3 | Adjust Swarm Think/Work slider or claim gifts |
| `!probe <trust\|launch\|config>` | S3 | Manage Von Neumann Probes |
| `!prestige` | Done | Advance to next universe after 100% conversion |
| `!top` / `!rank` / `!global` | All | Leaderboards and global clip stats |
| `!prefs color` | All | Toggle preferences |
| `!admin <stats\|save\|ban\|unban\|reset\|refresh>` | Admin | Bot administration (verified account only) |

## Tuning for 5,000 Players

1. **Standard Public IRCd (`flood_exempt: false`)**: Keep `outbound_rate_per_sec` around `0.8` and `reply_mode: "notice"`. The fair round-robin queue prevents one noisy player from starving others and coalesces stale pending replies.
2. **Flood-Exempt Bot Account (`flood_exempt: true`)**: On networks where your bot has oper/flood-exempt status (e.g., InspIRCd/UnrealIRCd/Ergo), enable `flood_exempt` for up to 1,000 msgs/sec outbound throughput.
3. **Scaling Beyond One Connection**: For >100 simultaneous active players/sec on a non-exempt public IRCd, shard across multiple bot connections/channels or pair with a lightweight web status view.
