package irc

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	// MaxIRCLineBytes is the classic RFC 1459 message length limit including CRLF.
	MaxIRCLineBytes = 512
	// PrefixHeadroom reserves space for server-prepended ":nick!user@host " prefix.
	PrefixHeadroom = 112
)

var (
	ErrEmptyMessage   = errors.New("empty IRC message")
	ErrInvalidControl = errors.New("IRC message contains illegal CR, LF, or NUL")
	ErrInvalidToken   = errors.New("IRC token is empty or contains invalid characters")
)

// Message represents a parsed IRCv3 message.
// Tags is nil when no IRCv3 tags are present to avoid per-line map allocations.
type Message struct {
	Tags    map[string]string
	Prefix  string
	Nick    string
	User    string
	Host    string
	Command string
	Params  []string
}

// ParseMessage parses a single IRC/IRCv3 wire line into a Message.
func ParseMessage(raw string) (Message, error) {
	var msg Message

	raw = strings.TrimSuffix(raw, "\r\n")
	raw = strings.TrimSuffix(raw, "\n")
	raw = strings.TrimSuffix(raw, "\r")

	if raw == "" {
		return msg, ErrEmptyMessage
	}
	for i := 0; i < len(raw); i++ {
		if raw[i] == '\r' || raw[i] == '\n' || raw[i] == 0 {
			return msg, ErrInvalidControl
		}
	}

	s := raw

	// Optional IRCv3 tags: @key=val;key2=val2
	if s[0] == '@' {
		sp := strings.IndexByte(s, ' ')
		if sp < 0 {
			return msg, ErrEmptyMessage
		}
		tagPart := s[1:sp]
		if tagPart != "" {
			msg.Tags = parseTags(tagPart)
		}
		s = skipSpaces(s[sp+1:])
		if s == "" {
			return msg, ErrEmptyMessage
		}
	}

	// Optional prefix: :nick!user@host or :server.name
	if s[0] == ':' {
		sp := strings.IndexByte(s, ' ')
		if sp < 0 {
			return msg, ErrEmptyMessage
		}
		msg.Prefix = s[1:sp]
		msg.Nick, msg.User, msg.Host = splitPrefix(msg.Prefix)
		s = skipSpaces(s[sp+1:])
		if s == "" {
			return msg, ErrEmptyMessage
		}
	}

	// Command
	if sp := strings.IndexByte(s, ' '); sp >= 0 {
		msg.Command = asciiUpper(s[:sp])
		s = skipSpaces(s[sp+1:])
	} else {
		msg.Command = asciiUpper(s)
		return msg, nil
	}

	if msg.Command == "" {
		return msg, ErrEmptyMessage
	}

	// Parameters
	if s != "" {
		// Pre-size conservatively to keep common 2-3 param lines to 1 allocation.
		params := make([]string, 0, 4)
		for s != "" {
			if s[0] == ':' {
				params = append(params, s[1:])
				break
			}
			sp := strings.IndexByte(s, ' ')
			if sp < 0 {
				params = append(params, s)
				break
			}
			params = append(params, s[:sp])
			s = skipSpaces(s[sp+1:])
		}
		msg.Params = params
	}

	return msg, nil
}

// Account returns the sender's verified IRCv3 account name from @account tag if present
// and non-empty (ignoring "*" which means unauthenticated).
func (m *Message) TagAccount() string {
	if m.Tags == nil {
		return ""
	}
	acc := m.Tags["account"]
	if acc == "" || acc == "*" {
		return ""
	}
	return acc
}

func parseTags(tagPart string) map[string]string {
	tags := make(map[string]string, 4)
	start := 0
	eq := -1
	for i := 0; i <= len(tagPart); i++ {
		if i == len(tagPart) || tagPart[i] == ';' {
			if i > start {
				if eq >= start {
					tags[tagPart[start:eq]] = unescapeTagValue(tagPart[eq+1 : i])
				} else {
					tags[tagPart[start:i]] = ""
				}
			}
			start = i + 1
			eq = -1
		} else if tagPart[i] == '=' && eq < start {
			eq = i
		}
	}
	return tags
}

func unescapeTagValue(v string) string {
	if strings.IndexByte(v, '\\') < 0 {
		return v
	}
	var b strings.Builder
	b.Grow(len(v))
	for i := 0; i < len(v); i++ {
		if v[i] == '\\' {
			if i+1 >= len(v) {
				// Trailing lone backslash is dropped per IRCv3 spec.
				break
			}
			i++
			switch v[i] {
			case ':':
				b.WriteByte(';')
			case 's':
				b.WriteByte(' ')
			case '\\':
				b.WriteByte('\\')
			case 'r':
				b.WriteByte('\r')
			case 'n':
				b.WriteByte('\n')
			default:
				b.WriteByte(v[i])
			}
			continue
		}
		b.WriteByte(v[i])
	}
	return b.String()
}

func splitPrefix(prefix string) (nick, user, host string) {
	excl := strings.IndexByte(prefix, '!')
	at := strings.IndexByte(prefix, '@')
	if excl >= 0 && at > excl {
		return prefix[:excl], prefix[excl+1 : at], prefix[at+1:]
	}
	if at >= 0 {
		return prefix[:at], "", prefix[at+1:]
	}
	return prefix, "", ""
}

func skipSpaces(s string) string {
	i := 0
	for i < len(s) && s[i] == ' ' {
		i++
	}
	return s[i:]
}

func asciiUpper(s string) string {
	need := false
	for i := 0; i < len(s); i++ {
		if s[i] >= 'a' && s[i] <= 'z' {
			need = true
			break
		}
	}
	if !need {
		return s
	}
	b := make([]byte, len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'a' && c <= 'z' {
			c -= 'a' - 'A'
		}
		b[i] = c
	}
	return string(b)
}

// SanitizeToken validates an IRC command or target token, rejecting CR, LF, NUL,
// whitespace, and ASCII control characters.
func SanitizeToken(s string) (string, error) {
	if s == "" {
		return "", ErrInvalidToken
	}
	for i := 0; i < len(s); i++ {
		b := s[i]
		if b <= 0x20 || b == 0x7f {
			return "", ErrInvalidToken
		}
	}
	return s, nil
}

// SanitizeText strips CR, LF, NUL, CTCP delimiter (0x01), and control chars (< 0x20, 0x7f).
// If allowIRCFormat is true, bold (0x02), color (0x03), and reset (0x0f) are preserved.
func SanitizeText(s string, allowIRCFormat bool) string {
	needsCopy := false
	for i := 0; i < len(s); i++ {
		b := s[i]
		if isUnsafeTextByte(b, allowIRCFormat) {
			needsCopy = true
			break
		}
	}
	if !needsCopy {
		return s
	}
	buf := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		b := s[i]
		if isUnsafeTextByte(b, allowIRCFormat) {
			continue
		}
		buf = append(buf, b)
	}
	return string(buf)
}

func isUnsafeTextByte(b byte, allowIRCFormat bool) bool {
	if b == 0x7f {
		return true
	}
	if b < 0x20 {
		if allowIRCFormat && (b == 0x02 || b == 0x03 || b == 0x0f) {
			return false
		}
		return true
	}
	return false
}

// FormatSafeLine formats one or more safe IRC wire lines (without trailing CRLF)
// for commands like PRIVMSG or NOTICE, enforcing RFC 1459 512-byte limits and
// splitting on UTF-8 rune boundaries (preferring spaces when reasonable).
func FormatSafeLine(cmd, target, text string, maxBytes int, allowIRCFormat bool) ([]string, error) {
	cmd, err := SanitizeToken(cmd)
	if err != nil {
		return nil, err
	}
	cmd = asciiUpper(cmd)
	target, err = SanitizeToken(target)
	if err != nil {
		return nil, err
	}
	clean := SanitizeText(text, allowIRCFormat)
	if clean == "" {
		return nil, nil
	}

	limit := maxBytes
	if limit <= 0 || limit > MaxIRCLineBytes {
		limit = MaxIRCLineBytes
	}
	// Format: "<CMD> <TARGET> :<PAYLOAD>\r\n" plus server prefix headroom.
	maxPayload := limit - PrefixHeadroom - len(cmd) - len(target) - 5
	if maxPayload < 32 {
		maxPayload = 32
	}

	header := cmd + " " + target + " :"
	if len(clean) <= maxPayload {
		return []string{header + clean}, nil
	}

	var out []string
	rem := clean
	for len(rem) > 0 {
		if len(rem) <= maxPayload {
			out = append(out, header+rem)
			break
		}
		cut := maxPayload
		// Walk back to a valid UTF-8 rune boundary.
		for cut > 0 && !utf8.RuneStart(rem[cut]) {
			cut--
		}
		if cut == 0 {
			_, size := utf8.DecodeRuneInString(rem)
			cut = size
		} else {
			// Prefer splitting at the last space in the second half of the chunk.
			if sp := strings.LastIndexByte(rem[:cut], ' '); sp > cut/2 {
				cut = sp
			}
		}
		chunk := strings.TrimRight(rem[:cut], " ")
		if chunk != "" {
			out = append(out, header+chunk)
		}
		rem = strings.TrimLeft(rem[cut:], " ")
	}
	return out, nil
}

// RedactRawLine redacts sensitive payloads from outbound or inbound IRC lines before logging.
func RedactRawLine(line string) string {
	trimmed := strings.TrimRight(line, "\r\n")
	if len(trimmed) >= 13 && strings.EqualFold(trimmed[:13], "AUTHENTICATE ") {
		arg := trimmed[13:]
		if arg == "+" || arg == "*" {
			return trimmed
		}
		return "AUTHENTICATE [REDACTED]"
	}
	if len(trimmed) >= 5 && strings.EqualFold(trimmed[:5], "PASS ") {
		return "PASS [REDACTED]"
	}
	if len(trimmed) >= 5 && strings.EqualFold(trimmed[:5], "OPER ") {
		return "OPER [REDACTED]"
	}
	return trimmed
}

// IsCTCP reports whether a PRIVMSG/NOTICE payload is a CTCP request/reply.
func IsCTCP(text string) bool {
	return len(text) > 0 && text[0] == 0x01
}
