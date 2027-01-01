package irc

import (
	"encoding/base64"
	"errors"
	"fmt"
)

const saslChunkSize = 400

// SASLState tracks IRCv3 SASL PLAIN negotiation state.
type SASLState uint8

const (
	SASLIdle SASLState = iota
	SASLRequested
	SASLAuthenticating
	SASLSucceeded
	SASLFailed
)

var (
	ErrSASLInvalidField = errors.New("SASL field contains illegal NUL, CR, or LF")
	ErrSASLFailed       = errors.New("SASL authentication failed")
	ErrSASLUnavailable  = errors.New("SASL PLAIN not supported by server")
)

// BuildSASLPlainChunks builds base64-encoded 400-byte chunks for RFC 4616 SASL PLAIN
// per the IRCv3 SASL 3.1/3.2 specification.
// Payload format: authzid NUL authcid NUL password
// If the encoded length is 0 or an exact multiple of 400 bytes, a final "+" chunk is appended.
func BuildSASLPlainChunks(authzid, authcid, password string) ([]string, error) {
	if hasSASLForbiddenByte(authzid) || hasSASLForbiddenByte(authcid) || hasSASLForbiddenByte(password) {
		return nil, ErrSASLInvalidField
	}

	raw := make([]byte, 0, len(authzid)+1+len(authcid)+1+len(password))
	raw = append(raw, authzid...)
	raw = append(raw, 0)
	raw = append(raw, authcid...)
	raw = append(raw, 0)
	raw = append(raw, password...)

	encoded := base64.StdEncoding.EncodeToString(raw)
	// Wipe raw credential bytes immediately after encoding.
	clear(raw)

	if len(encoded) == 0 {
		return []string{"+"}, nil
	}

	numChunks := (len(encoded) + saslChunkSize - 1) / saslChunkSize
	if len(encoded)%saslChunkSize == 0 {
		numChunks++
	}
	chunks := make([]string, 0, numChunks)
	for off := 0; off < len(encoded); off += saslChunkSize {
		end := off + saslChunkSize
		if end > len(encoded) {
			end = len(encoded)
		}
		chunks = append(chunks, encoded[off:end])
	}
	if len(encoded)%saslChunkSize == 0 {
		chunks = append(chunks, "+")
	}
	return chunks, nil
}

func hasSASLForbiddenByte(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == 0 || s[i] == '\r' || s[i] == '\n' {
			return true
		}
	}
	return false
}

// SASLHandler drives the IRCv3 SASL PLAIN state machine.
type SASLHandler struct {
	state   SASLState
	chunks  []string
	nextIdx int
	account string
	errMsg  string
}

// NewSASLHandler creates a handler ready to authenticate using PLAIN.
func NewSASLHandler(authzid, authcid, password string) (*SASLHandler, error) {
	chunks, err := BuildSASLPlainChunks(authzid, authcid, password)
	if err != nil {
		return nil, err
	}
	return &SASLHandler{
		state:  SASLIdle,
		chunks: chunks,
	}, nil
}

// State returns the current SASL state.
func (h *SASLHandler) State() SASLState { return h.state }

// Account returns the account name reported by RPL_LOGGEDIN (900), if any.
func (h *SASLHandler) Account() string { return h.account }

// Err returns a descriptive error when State() == SASLFailed.
func (h *SASLHandler) Err() error {
	if h.state != SASLFailed {
		return nil
	}
	if h.errMsg != "" {
		return fmt.Errorf("%w: %s", ErrSASLFailed, h.errMsg)
	}
	return ErrSASLFailed
}

// Begin emits the initial AUTHENTICATE PLAIN line.
func (h *SASLHandler) Begin() string {
	h.state = SASLRequested
	h.nextIdx = 0
	return "AUTHENTICATE PLAIN"
}

// HandleMessage processes SASL-relevant IRC messages and returns outbound lines to send
// and whether the SASL exchange has finished (either succeeded or failed).
func (h *SASLHandler) HandleMessage(msg Message) (out []string, done bool) {
	switch msg.Command {
	case "AUTHENTICATE":
		if len(msg.Params) > 0 && msg.Params[0] == "+" {
			switch h.state {
			case SASLRequested:
				h.state = SASLAuthenticating
				if len(h.chunks) == 0 {
					return []string{"AUTHENTICATE +"}, false
				}
				out = make([]string, len(h.chunks))
				for i, chunk := range h.chunks {
					out[i] = "AUTHENTICATE " + chunk
				}
				h.nextIdx = len(h.chunks)
				h.clearSecrets()
				return out, false
			case SASLAuthenticating:
				return []string{h.Abort("unexpected SASL challenge")}, true
			}
		}
	case "900": // RPL_LOGGEDIN <nick> <nick!user@host> <account> :text
		if len(msg.Params) >= 3 && msg.Params[2] != "" && msg.Params[2] != "*" {
			h.account = msg.Params[2]
		}
		return nil, false
	case "903": // RPL_SASLSUCCESS
		h.state = SASLSucceeded
		h.clearSecrets()
		return nil, true
	case "902", "904", "905", "906", "907":
		reason := msg.Command
		if len(msg.Params) > 0 {
			reason = msg.Command + " " + msg.Params[len(msg.Params)-1]
		}
		h.state = SASLFailed
		h.errMsg = reason
		h.clearSecrets()
		return nil, true
	}
	return nil, false
}

// Abort returns "AUTHENTICATE *" and marks SASL as failed.
func (h *SASLHandler) Abort(reason string) string {
	h.state = SASLFailed
	h.errMsg = reason
	h.clearSecrets()
	return "AUTHENTICATE *"
}

func (h *SASLHandler) clearSecrets() {
	for i := range h.chunks {
		h.chunks[i] = ""
	}
	h.chunks = nil
}

// CapSupportsSASLPlain checks whether a CAP LS value for "sasl" allows PLAIN.
// Per IRCv3 SASL 3.1, an empty value means all mechanisms are allowed.
// Per IRCv3 SASL 3.2, value is a comma-separated list of mechanisms.
func CapSupportsSASLPlain(capVal string) bool {
	if capVal == "" {
		return true
	}
	start := 0
	for i := 0; i <= len(capVal); i++ {
		if i == len(capVal) || capVal[i] == ',' {
			mech := capVal[start:i]
			if len(mech) == 5 &&
				(mech[0] == 'P' || mech[0] == 'p') &&
				(mech[1] == 'L' || mech[1] == 'l') &&
				(mech[2] == 'A' || mech[2] == 'a') &&
				(mech[3] == 'I' || mech[3] == 'i') &&
				(mech[4] == 'N' || mech[4] == 'n') {
				return true
			}
			start = i + 1
		}
	}
	return false
}
