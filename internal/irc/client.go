package irc

import (
	"bufio"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"net"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"paperclips-irc/internal/config"
)

const (
	// MaxInboundLineBytes hard-caps incoming wire lines to avoid OOM from hostile servers.
	MaxInboundLineBytes = 8192
	defaultSASLTimeout  = 15 * time.Second
	dialTimeout         = 15 * time.Second
	writeTimeout        = 10 * time.Second
	maxCapsEntries      = 256
	maxNickCacheEntries = 50000
	maxNickRetries      = 5
)

// IncomingEvent represents a sanitized PRIVMSG routed to the bot layer.
type IncomingEvent struct {
	Target  string // channel name or bot nick for PM
	Nick    string
	Account string // verified IRCv3 account if known
	Text    string
	IsPM    bool
	Time    time.Time
}

// Client manages a resilient, security-hardened IRCv3 connection with TLS + SASL PLAIN.
type Client struct {
	cfg     config.Config
	log     *slog.Logger
	handler func(IncomingEvent)
	outQ    *OutboundQueue

	mu             sync.RWMutex
	tlsConfig      *tls.Config
	saslTimeout    time.Duration
	currentNick    string
	maxLineBytes   int
	botModeFlag    string
	nickToAccount  map[string]string
	capsLS         map[string]string
	capsAck        map[string]bool
	capReqPending  bool
	capSentEnd     bool
	capAckReceived bool

	lastRead atomic.Int64
	ready    atomic.Bool
}

// NewClient constructs a new IRCv3 Client.
func NewClient(cfg config.Config, logger *slog.Logger, handler func(IncomingEvent)) *Client {
	if logger == nil {
		logger = slog.Default()
	}
	return &Client{
		cfg:           cfg,
		log:           logger,
		handler:       handler,
		outQ:          NewOutboundQueue(cfg.OutboundQueueSize, cfg.OutboundRatePerSec, cfg.OutboundBurst, cfg.FloodExempt),
		saslTimeout:   defaultSASLTimeout,
		currentNick:   cfg.Nick,
		maxLineBytes:  MaxIRCLineBytes,
		nickToAccount: make(map[string]string, 512),
		capsLS:        make(map[string]string, 16),
		capsAck:       make(map[string]bool, 8),
	}
}

// SetTLSConfig configures a custom *tls.Config (e.g., custom RootCAs for verified TLS testing).
func (c *Client) SetTLSConfig(tlsCfg *tls.Config) {
	c.mu.Lock()
	if tlsCfg != nil {
		c.tlsConfig = tlsCfg.Clone()
	} else {
		c.tlsConfig = nil
	}
	c.mu.Unlock()
}

// SetSASLTimeout overrides the SASL/registration timeout (used by tests).
func (c *Client) SetSASLTimeout(d time.Duration) {
	if d <= 0 {
		return
	}
	c.mu.Lock()
	c.saslTimeout = d
	c.mu.Unlock()
}

func (c *Client) getSASLTimeout() time.Duration {
	c.mu.RLock()
	d := c.saslTimeout
	c.mu.RUnlock()
	if d <= 0 {
		return defaultSASLTimeout
	}
	return d
}

// OutboundQueue returns the underlying outbound queue for metrics inspection.
func (c *Client) OutboundQueue() *OutboundQueue {
	return c.outQ
}

// SendReply safely formats and queues a PRIVMSG or NOTICE reply.
func (c *Client) SendReply(cmd, target, text string, allowIRCFormat bool) error {
	c.mu.RLock()
	maxLen := c.maxLineBytes
	c.mu.RUnlock()

	lines, err := FormatSafeLine(cmd, target, text, maxLen, allowIRCFormat)
	if err != nil {
		return err
	}
	for _, line := range lines {
		c.outQ.EnqueueFair(target, line)
	}
	return nil
}

// SendQuit sends a graceful QUIT immediately via the priority control queue.
func (c *Client) SendQuit(reason string) {
	clean := SanitizeText(reason, false)
	if clean == "" {
		clean = "Shutting down"
	}
	c.outQ.EnqueueControl("QUIT :" + clean)
}

// Run maintains the IRC connection with exponential backoff and jitter until ctx is canceled.
func (c *Client) Run(ctx context.Context) error {
	backoff := 2 * time.Second
	const maxBackoff = 60 * time.Second

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		start := time.Now()
		err := c.runSession(ctx)
		c.ready.Store(false)

		if ctx.Err() != nil {
			return ctx.Err()
		}

		// Reset backoff after a healthy session lasting over a minute.
		if time.Since(start) > time.Minute {
			backoff = 2 * time.Second
		}

		// Add up to 25% jitter to avoid thundering-herd reconnects.
		jitter := time.Duration(rand.Int64N(int64(backoff/4) + 1))
		wait := backoff + jitter
		c.log.Warn("IRC session ended; reconnecting", "err", err, "retry_in", wait)

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}

		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

func (c *Client) dial(ctx context.Context) (net.Conn, error) {
	addr := net.JoinHostPort(c.cfg.ServerHost, strconv.Itoa(c.cfg.ServerPort))
	dialer := &net.Dialer{Timeout: dialTimeout, KeepAlive: 30 * time.Second}

	if c.cfg.UseTLS {
		c.mu.RLock()
		customTLS := c.tlsConfig
		c.mu.RUnlock()

		var tlsCfg *tls.Config
		if customTLS != nil {
			tlsCfg = customTLS.Clone()
			if tlsCfg.MinVersion < tls.VersionTLS12 {
				tlsCfg.MinVersion = tls.VersionTLS12
			}
			if tlsCfg.ServerName == "" {
				tlsCfg.ServerName = c.cfg.ServerHost
			}
		} else {
			tlsCfg = &tls.Config{
				MinVersion:         tls.VersionTLS12,
				ServerName:         c.cfg.ServerHost,
				InsecureSkipVerify: c.cfg.TLSInsecureSkipVerify,
			}
		}
		if tlsCfg.InsecureSkipVerify {
			c.log.Warn("TLS certificate verification disabled via configuration")
		}
		tlsDialer := &tls.Dialer{NetDialer: dialer, Config: tlsCfg}
		return tlsDialer.DialContext(ctx, "tcp", addr)
	}

	if c.cfg.RequireSASL && !c.cfg.AllowInsecurePlaintextSASL {
		return nil, errors.New("refusing plaintext SASL connection without TLS")
	}
	c.log.Warn("Connecting without TLS (allow_insecure_plaintext_sasl enabled)")
	return dialer.DialContext(ctx, "tcp", addr)
}

func (c *Client) writeRawLine(conn net.Conn, writeMu *sync.Mutex, line string, timeout time.Duration) error {
	for i := 0; i < len(line); i++ {
		if line[i] == '\r' || line[i] == '\n' || line[i] == 0 {
			c.log.Warn("refusing to write unsafe outbound IRC line containing control byte")
			return ErrInvalidControl
		}
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(timeout))
	_, err := conn.Write([]byte(line + "\r\n"))
	return err
}

func (c *Client) runSession(ctx context.Context) error {
	conn, err := c.dial(ctx)
	if err != nil {
		return fmt.Errorf("dial: %w", err)
	}
	defer conn.Close()

	sessCtx, cancel := context.WithCancel(context.Background())
	defer cancel()

	saslTimeout := c.getSASLTimeout()
	regDeadline := max(saslTimeout*2, 2*time.Second)
	_ = conn.SetReadDeadline(time.Now().Add(regDeadline))

	// Reset per-session state.
	c.outQ.ResetControl()
	c.mu.Lock()
	c.currentNick = c.cfg.Nick
	c.maxLineBytes = MaxIRCLineBytes
	c.botModeFlag = ""
	c.capReqPending = false
	c.capSentEnd = false
	c.capAckReceived = false
	clear(c.nickToAccount)
	clear(c.capsLS)
	clear(c.capsAck)
	c.mu.Unlock()
	c.lastRead.Store(time.Now().UnixNano())

	var sasl *SASLHandler
	if c.cfg.RequireSASL {
		sasl, err = NewSASLHandler(c.cfg.SASLAuthzID, c.cfg.SASLUsername, c.cfg.SASLPassword)
		if err != nil {
			return fmt.Errorf("init sasl: %w", err)
		}
	}

	var writeMu sync.Mutex
	var writeErrCh = make(chan error, 1)
	var wg sync.WaitGroup

	// Writer goroutine.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			line, _, ok := c.outQ.Dequeue(sessCtx)
			if !ok {
				return
			}
			if err := c.writeRawLine(conn, &writeMu, line, writeTimeout); err != nil {
				if errors.Is(err, ErrInvalidControl) {
					continue
				}
				select {
				case writeErrCh <- fmt.Errorf("write: %w", err):
				default:
				}
				cancel()
				return
			}
			c.log.Debug("IRC >>", "line", RedactRawLine(line))
		}
	}()

	// Keepalive watchdog goroutine.
	wg.Add(1)
	go func() {
		defer wg.Done()
		interval := time.Duration(c.cfg.PingIntervalSec) * time.Second
		timeout := time.Duration(c.cfg.PingTimeoutSec) * time.Second
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-sessCtx.Done():
				return
			case <-ticker.C:
				last := time.Unix(0, c.lastRead.Load())
				if time.Since(last) > interval+timeout {
					c.log.Warn("IRC keepalive timeout; closing connection")
					cancel()
					_ = conn.Close()
					return
				}
				c.outQ.EnqueueControl("PING :keepalive-" + strconv.FormatInt(time.Now().Unix(), 10))
			}
		}
	}()

	// External shutdown watcher: send graceful QUIT directly before closing socket.
	wg.Add(1)
	go func() {
		defer wg.Done()
		select {
		case <-ctx.Done():
			_ = c.writeRawLine(conn, &writeMu, "QUIT :PaperclipsBot shutting down", time.Second)
			cancel()
			_ = conn.Close()
		case <-sessCtx.Done():
			_ = conn.Close()
		}
	}()

	// Kick off IRCv3 registration.
	c.outQ.EnqueueControl("CAP LS 302")
	c.outQ.EnqueueControl("NICK " + c.cfg.Nick)
	c.outQ.EnqueueControl(fmt.Sprintf("USER %s 0 * :%s", c.cfg.Username, SanitizeText(c.cfg.Realname, false)))

	nickRetries := 0
	reader := bufio.NewReaderSize(conn, MaxInboundLineBytes+64)

	readErr := func() error {
		for {
			line, err := readLineBounded(reader, MaxInboundLineBytes)
			if err != nil {
				var ne net.Error
				if !c.ready.Load() && errors.As(err, &ne) && ne.Timeout() {
					if sasl != nil && (sasl.State() == SASLRequested || sasl.State() == SASLAuthenticating) {
						_ = c.writeRawLine(conn, &writeMu, sasl.Abort("timeout"), time.Second)
						return errors.New("SASL authentication timed out")
					}
					return errors.New("IRC registration timed out")
				}
				return err
			}
			c.lastRead.Store(time.Now().UnixNano())

			msg, perr := ParseMessage(line)
			if perr != nil {
				continue
			}

			if msg.Command == "PING" {
				arg := ""
				if len(msg.Params) > 0 {
					arg = msg.Params[len(msg.Params)-1]
				}
				c.outQ.EnqueueControl("PONG :" + SanitizeText(arg, false))
				continue
			}

			if msg.Command == "PONG" {
				continue
			}

			switch msg.Command {
			case "CAP":
				handledErr, startSASL, sendEnd := c.handleCAP(msg, sasl != nil)
				if handledErr != nil {
					return handledErr
				}
				if startSASL && sasl != nil {
					c.outQ.EnqueueControl(sasl.Begin())
					_ = conn.SetReadDeadline(time.Now().Add(saslTimeout))
				}
				if sendEnd {
					c.outQ.EnqueueControl("CAP END")
				}

			case "410": // ERR_INVALIDCAPCMD
				if sasl != nil && !c.ready.Load() {
					return ErrSASLUnavailable
				}

			case "421": // ERR_UNKNOWNCOMMAND
				if sasl != nil && !c.ready.Load() && len(msg.Params) >= 2 && strings.EqualFold(msg.Params[1], "CAP") {
					return ErrSASLUnavailable
				}

			case "AUTHENTICATE", "900", "902", "903", "904", "905", "906", "907":
				if sasl != nil {
					out, done := sasl.HandleMessage(msg)
					for _, l := range out {
						c.outQ.EnqueueControl(l)
					}
					if msg.Command == "900" && sasl.Account() != "" {
						c.setAccount(c.getNick(), sasl.Account())
					}
					if done {
						if sasl.State() == SASLFailed {
							return sasl.Err()
						}
						c.mu.Lock()
						needEnd := !c.capSentEnd
						c.capSentEnd = true
						c.mu.Unlock()
						if needEnd {
							c.outQ.EnqueueControl("CAP END")
						}
					}
				}

			case "001": // RPL_WELCOME
				if len(msg.Params) > 0 && msg.Params[0] != "" {
					c.mu.Lock()
					c.currentNick = msg.Params[0]
					c.mu.Unlock()
				}
				c.ready.Store(true)
				// Registration succeeded; clear registration read deadline (keepalive governs idle).
				_ = conn.SetReadDeadline(time.Time{})
				c.log.Info("IRC registered", "nick", c.getNick(), "server", c.cfg.ServerHost)
				for _, ch := range c.cfg.Channels {
					c.outQ.EnqueueControl("JOIN " + ch)
				}

			case "005": // RPL_ISUPPORT
				c.handleISupport(msg)

			case "433": // ERR_NICKNAMEINUSE
				if !c.ready.Load() {
					nickRetries++
					if nickRetries > maxNickRetries {
						return fmt.Errorf("nickname in use after %d retries", maxNickRetries)
					}
					c.mu.Lock()
					c.currentNick += "_"
					next := c.currentNick
					c.mu.Unlock()
					c.outQ.EnqueueControl("NICK " + next)
				}

			case "JOIN":
				// extended-join: JOIN #chan account :realname
				if len(msg.Params) >= 2 && msg.Nick != "" {
					acc := msg.Params[1]
					if acc == "*" {
						acc = ""
					}
					c.setAccount(msg.Nick, acc)
				}

			case "ACCOUNT":
				if msg.Nick != "" && len(msg.Params) >= 1 {
					acc := msg.Params[0]
					if acc == "*" {
						acc = ""
					}
					c.setAccount(msg.Nick, acc)
				}

			case "NICK":
				if msg.Nick != "" && len(msg.Params) >= 1 {
					newNick := msg.Params[0]
					c.renameNick(msg.Nick, newNick)
					if strings.EqualFold(msg.Nick, c.getNick()) {
						c.mu.Lock()
						c.currentNick = newNick
						c.mu.Unlock()
					}
				}

			case "QUIT":
				if msg.Nick != "" {
					c.deleteNick(msg.Nick)
				}

			case "PART":
				// Only evict on PART for single-channel bots; multi-channel bots rely on QUIT
				// so a user parting one channel keeps their cached account in another.
				if len(c.cfg.Channels) <= 1 && msg.Nick != "" && !strings.EqualFold(msg.Nick, c.getNick()) {
					c.deleteNick(msg.Nick)
				}

			case "KICK":
				if len(c.cfg.Channels) <= 1 && len(msg.Params) >= 2 && !strings.EqualFold(msg.Params[1], c.getNick()) {
					c.deleteNick(msg.Params[1])
				}

			case "PRIVMSG":
				c.handlePrivmsg(msg)

			case "NOTICE":
				// Anti-loop: never route NOTICE to command handler.

			case "ERROR":
				reason := ""
				if len(msg.Params) > 0 {
					reason = msg.Params[len(msg.Params)-1]
				}
				return fmt.Errorf("server ERROR: %s", reason)
			}
		}
	}()

	cancel()
	wg.Wait()

	select {
	case werr := <-writeErrCh:
		if readErr == nil {
			return werr
		}
	default:
	}
	return readErr
}

func (c *Client) handleCAP(msg Message, requireSASL bool) (err error, startSASL bool, sendEnd bool) {
	if len(msg.Params) < 2 {
		return nil, false, false
	}
	sub := strings.ToUpper(msg.Params[1])
	multiline := len(msg.Params) >= 4 && msg.Params[2] == "*"
	capsStr := msg.Params[len(msg.Params)-1]

	switch sub {
	case "LS":
		c.mu.Lock()
		for _, tok := range strings.Fields(capsStr) {
			if len(c.capsLS) >= maxCapsEntries {
				break
			}
			if eq := strings.IndexByte(tok, '='); eq >= 0 {
				c.capsLS[strings.ToLower(tok[:eq])] = tok[eq+1:]
			} else {
				c.capsLS[strings.ToLower(tok)] = ""
			}
		}
		if multiline {
			c.mu.Unlock()
			return nil, false, false
		}

		// Finished receiving CAP LS. Check SASL if required.
		saslVal, hasSASL := c.capsLS["sasl"]
		if requireSASL && (!hasSASL || !CapSupportsSASLPlain(saslVal)) {
			c.mu.Unlock()
			return ErrSASLUnavailable, false, false
		}

		wanted := []string{"sasl", "account-tag", "extended-join", "account-notify", "server-time", "multi-prefix"}
		var req []string
		for _, capName := range wanted {
			if _, ok := c.capsLS[capName]; ok {
				if capName == "sasl" && !requireSASL {
					continue
				}
				req = append(req, capName)
			}
		}

		if len(req) > 0 {
			c.capReqPending = true
			c.mu.Unlock()
			c.outQ.EnqueueControl("CAP REQ :" + strings.Join(req, " "))
			return nil, false, false
		}

		needEnd := !c.capSentEnd && !requireSASL
		if needEnd {
			c.capSentEnd = true
		}
		c.mu.Unlock()
		return nil, false, needEnd

	case "ACK":
		c.mu.Lock()
		for _, tok := range strings.Fields(capsStr) {
			if tok == "" {
				continue
			}
			removed := false
			for len(tok) > 0 && (tok[0] == '~' || tok[0] == '=' || tok[0] == '-') {
				if tok[0] == '-' {
					removed = true
				}
				tok = tok[1:]
			}
			if tok == "" {
				continue
			}
			key := strings.ToLower(tok)
			if removed {
				delete(c.capsAck, key)
			} else {
				c.capsAck[key] = true
			}
		}
		if multiline {
			c.mu.Unlock()
			return nil, false, false
		}
		c.capReqPending = false
		c.capAckReceived = true
		hasSASL := c.capsAck["sasl"]
		if requireSASL {
			c.mu.Unlock()
			if !hasSASL {
				return ErrSASLUnavailable, false, false
			}
			return nil, true, false
		}
		needEnd := !c.capSentEnd
		if needEnd {
			c.capSentEnd = true
		}
		c.mu.Unlock()
		return nil, false, needEnd

	case "NAK":
		if multiline {
			return nil, false, false
		}
		c.mu.Lock()
		c.capReqPending = false
		if requireSASL {
			c.mu.Unlock()
			return ErrSASLUnavailable, false, false
		}
		needEnd := !c.capSentEnd
		if needEnd {
			c.capSentEnd = true
		}
		c.mu.Unlock()
		return nil, false, needEnd
	}
	return nil, false, false
}

func (c *Client) handleISupport(msg Message) {
	if len(msg.Params) < 2 {
		return
	}
	c.mu.Lock()
	var botMode string
	for _, tok := range msg.Params[1 : len(msg.Params)-1] {
		if strings.HasPrefix(tok, "LINELEN=") {
			if n, err := strconv.Atoi(tok[8:]); err == nil && n >= 256 && n <= MaxIRCLineBytes {
				c.maxLineBytes = n
			}
		} else if strings.HasPrefix(tok, "BOT=") && len(tok) == 5 {
			ch := tok[4]
			if (ch >= 'A' && ch <= 'Z') || (ch >= 'a' && ch <= 'z') {
				c.botModeFlag = tok[4:]
				botMode = c.botModeFlag
			}
		}
	}
	nick := c.currentNick
	c.mu.Unlock()

	if botMode != "" && nick != "" {
		c.outQ.EnqueueControl("MODE " + nick + " +" + botMode)
	}
}

func (c *Client) handlePrivmsg(msg Message) {
	if c.handler == nil || len(msg.Params) < 2 {
		return
	}
	target := msg.Params[0]
	text := msg.Params[1]
	// Ignore CTCP requests silently (anti-amplification).
	if IsCTCP(text) {
		return
	}
	myNick := c.getNick()
	// Ignore own messages (anti-loop).
	if strings.EqualFold(msg.Nick, myNick) {
		return
	}
	// Resolve account: prefer @account IRCv3 tag, fallback to tracked cache.
	account := msg.TagAccount()
	if account == "" && msg.Nick != "" {
		account = c.lookupAccount(msg.Nick)
	}

	isPM := strings.EqualFold(target, myNick)
	c.handler(IncomingEvent{
		Target:  target,
		Nick:    msg.Nick,
		Account: account,
		Text:    text,
		IsPM:    isPM,
		Time:    time.Now(),
	})
}

func (c *Client) getNick() string {
	c.mu.RLock()
	n := c.currentNick
	c.mu.RUnlock()
	return n
}

func (c *Client) setAccount(nick, account string) {
	key := asciiLowerIfNeeded(nick)
	c.mu.Lock()
	if account == "" {
		delete(c.nickToAccount, key)
	} else {
		if _, exists := c.nickToAccount[key]; exists || len(c.nickToAccount) < maxNickCacheEntries {
			c.nickToAccount[key] = account
		}
	}
	c.mu.Unlock()
}

func (c *Client) lookupAccount(nick string) string {
	key := asciiLowerIfNeeded(nick)
	c.mu.RLock()
	acc := c.nickToAccount[key]
	c.mu.RUnlock()
	return acc
}

func (c *Client) renameNick(oldNick, newNick string) {
	oldKey := asciiLowerIfNeeded(oldNick)
	newKey := asciiLowerIfNeeded(newNick)
	c.mu.Lock()
	if acc, ok := c.nickToAccount[oldKey]; ok {
		delete(c.nickToAccount, oldKey)
		c.nickToAccount[newKey] = acc
	}
	c.mu.Unlock()
}

func (c *Client) deleteNick(nick string) {
	key := asciiLowerIfNeeded(nick)
	c.mu.Lock()
	delete(c.nickToAccount, key)
	c.mu.Unlock()
}

// readLineBounded reads a single line up to maxBytes to defend against unbounded lines.
func readLineBounded(r *bufio.Reader, maxBytes int) (string, error) {
	var buf []byte
	for {
		frag, isPrefix, err := r.ReadLine()
		if err != nil {
			return "", err
		}
		if len(buf)+len(frag) > maxBytes {
			// Discard the remainder of the oversized line to keep stream synced.
			for isPrefix {
				_, isPrefix, err = r.ReadLine()
				if err != nil {
					return "", err
				}
			}
			return "", ErrInvalidControl
		}
		if !isPrefix && len(buf) == 0 {
			return string(frag), nil
		}
		buf = append(buf, frag...)
		if !isPrefix {
			return string(buf), nil
		}
	}
}
