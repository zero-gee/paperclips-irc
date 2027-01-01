package irc

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"paperclips-irc/internal/config"
)

func TestParseMessageAndTags(t *testing.T) {
	raw := "@account=alice;time=2026-01-01T00\\:00\\:00Z;msg=hi\\sthere\\:\\\\ :Alice!~a@host.tld PRIVMSG #paperclips :!clip 5\r\n"
	msg, err := ParseMessage(raw)
	if err != nil {
		t.Fatalf("ParseMessage error: %v", err)
	}
	if msg.TagAccount() != "alice" {
		t.Fatalf("expected account alice, got %q", msg.TagAccount())
	}
	if msg.Tags["msg"] != "hi there;\\" {
		t.Fatalf("unexpected unescaped tag value: %q", msg.Tags["msg"])
	}
	if msg.Nick != "Alice" || msg.User != "~a" || msg.Host != "host.tld" {
		t.Fatalf("unexpected prefix split: %s!%s@%s", msg.Nick, msg.User, msg.Host)
	}
	if msg.Command != "PRIVMSG" || len(msg.Params) != 2 || msg.Params[1] != "!clip 5" {
		t.Fatalf("unexpected cmd/params: %s %#v", msg.Command, msg.Params)
	}

	// No tags -> Tags map must stay nil (zero alloc optimization).
	plain, err := ParseMessage(":bob!b@h PING :123")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if plain.Tags != nil {
		t.Fatal("expected nil Tags map for untagged message")
	}

	// Embedded CRLF / NUL rejected.
	for _, bad := range []string{"PRIVMSG #a :hi\r\nQUIT", "PRIVMSG #a :hi\x00bye", ""} {
		if _, err := ParseMessage(bad); err == nil {
			t.Fatalf("expected error for invalid line %q", bad)
		}
	}
}

func TestFormatSafeLineAndRedaction(t *testing.T) {
	lines, err := FormatSafeLine("NOTICE", "alice", "hello\r\nQUIT :pwn\x01VERSION\x01world", 512, false)
	if err != nil {
		t.Fatalf("FormatSafeLine error: %v", err)
	}
	if len(lines) != 1 {
		t.Fatalf("expected 1 line, got %d", len(lines))
	}
	if strings.ContainsAny(lines[0], "\r\n\x00\x01") {
		t.Fatalf("control bytes leaked into formatted line: %q", lines[0])
	}

	// Long Unicode text splits cleanly within byte limit.
	long := strings.Repeat("αβγδε ", 120)
	split, err := FormatSafeLine("PRIVMSG", "#paperclips", long, 512, false)
	if err != nil {
		t.Fatalf("split error: %v", err)
	}
	if len(split) < 2 {
		t.Fatalf("expected multi-line split, got %d", len(split))
	}
	for _, l := range split {
		if len(l)+PrefixHeadroom+2 > 512 {
			t.Fatalf("split line exceeded RFC 512 byte headroom: %d bytes", len(l))
		}
	}

	if got := RedactRawLine("AUTHENTICATE YWxpY2UAYWxpY2UAc2VjcmV0"); got != "AUTHENTICATE [REDACTED]" {
		t.Fatalf("expected SASL redaction, got %q", got)
	}
	if got := RedactRawLine("AUTHENTICATE +"); got != "AUTHENTICATE +" {
		t.Fatalf("expected AUTHENTICATE + unredacted, got %q", got)
	}
}

func TestBuildSASLPlainChunks(t *testing.T) {
	chunks, err := BuildSASLPlainChunks("", "alice", "hunter2")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(chunks) != 1 {
		t.Fatalf("expected 1 chunk, got %d", len(chunks))
	}
	dec, err := base64.StdEncoding.DecodeString(chunks[0])
	if err != nil {
		t.Fatal(err)
	}
	if string(dec) != "\x00alice\x00hunter2" {
		t.Fatalf("unexpected decoded payload: %q", string(dec))
	}

	// Exact 400-byte base64 payload (300 raw bytes) MUST end with "+".
	pw := strings.Repeat("A", 300-2-len("u"))
	exact, err := BuildSASLPlainChunks("", "u", pw)
	if err != nil {
		t.Fatal(err)
	}
	if len(exact) != 2 || len(exact[0]) != 400 || exact[1] != "+" {
		t.Fatalf("expected [400-byte chunk, '+'], got lens=%v last=%q", len(exact), exact[len(exact)-1])
	}

	// NUL / CR / LF rejected.
	if _, err := BuildSASLPlainChunks("", "a\x00b", "pw"); err == nil {
		t.Fatal("expected error for NUL in authcid")
	}
}

func TestOutboundQueueFairnessAndPriority(t *testing.T) {
	q := NewOutboundQueue(100, 1000, 10, true)
	q.EnqueueFair("alice", "NOTICE alice :a1")
	q.EnqueueFair("alice", "NOTICE alice :a2")
	q.EnqueueFair("alice", "NOTICE alice :a3")
	q.EnqueueFair("alice", "NOTICE alice :a4")
	q.EnqueueFair("alice", "NOTICE alice :a5") // coalesces a1
	q.EnqueueFair("bob", "NOTICE bob :b1")
	q.EnqueueControl("PONG :srv")

	ctx := context.Background()
	line, isCtrl, ok := q.Dequeue(ctx)
	if !ok || !isCtrl || line != "PONG :srv" {
		t.Fatalf("expected priority control PONG first, got %q ctrl=%t", line, isCtrl)
	}
	l1, _, _ := q.Dequeue(ctx)
	l2, _, _ := q.Dequeue(ctx)
	l3, _, _ := q.Dequeue(ctx)
	l4, _, _ := q.Dequeue(ctx)
	l5, _, _ := q.Dequeue(ctx)
	if l1 != "NOTICE alice :a2" || l2 != "NOTICE bob :b1" || l3 != "NOTICE alice :a3" || l4 != "NOTICE alice :a4" || l5 != "NOTICE alice :a5" {
		t.Fatalf("unexpected fair order: %q, %q, %q, %q, %q", l1, l2, l3, l4, l5)
	}
	if st := q.Stats(); st.Coalesced != 1 {
		t.Fatalf("expected 1 coalesced message, got %d", st.Coalesced)
	}
}

func TestClientSASLIntegration(t *testing.T) {
	srv := newMockIRCServer(t, false, false)

	cfg := config.Default()
	cfg.ServerHost = "127.0.0.1"
	cfg.ServerPort = srv.port()
	cfg.UseTLS = false
	cfg.AllowInsecurePlaintextSASL = true
	cfg.RequireSASL = true
	cfg.Nick = "PaperclipsBot"
	cfg.SASLUsername = "PaperclipsBot"
	cfg.SASLPassword = "test-password"
	cfg.Channels = []string{"#paperclips"}
	cfg.FloodExempt = true
	cfg.Normalize()

	gotEvt := make(chan IncomingEvent, 1)
	cl := NewClient(cfg, nil, func(ev IncomingEvent) {
		gotEvt <- ev
	})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = cl.Run(ctx) }()

	select {
	case encoded := <-srv.authedCh:
		dec, _ := base64.StdEncoding.DecodeString(encoded)
		if string(dec) != "\x00PaperclipsBot\x00test-password" {
			t.Fatalf("unexpected SASL payload: %q", string(dec))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SASL PLAIN handshake")
	}

	// Send a tagged PRIVMSG and a CTCP/NOTICE (must be ignored).
	srv.sendCh <- ":spam!s@h NOTICE PaperclipsBot :!clip"
	srv.sendCh <- ":spam!s@h PRIVMSG PaperclipsBot :\x01VERSION\x01"
	srv.sendCh <- "@account=alice :Alice!a@h PRIVMSG #paperclips :!start"

	select {
	case ev := <-gotEvt:
		if ev.Account != "alice" || ev.Nick != "Alice" || ev.Text != "!start" {
			t.Fatalf("unexpected event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PRIVMSG event")
	}
}

func TestClientAbortsWhenSASLFails(t *testing.T) {
	srv := newMockIRCServer(t, true, false)

	cfg := config.Default()
	cfg.ServerHost = "127.0.0.1"
	cfg.ServerPort = srv.port()
	cfg.UseTLS = false
	cfg.AllowInsecurePlaintextSASL = true
	cfg.RequireSASL = true
	cfg.Nick = "FailBot"
	cfg.SASLUsername = "FailBot"
	cfg.SASLPassword = "wrong"
	cfg.Normalize()

	cl := NewClient(cfg, nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	err := cl.runSession(ctx)
	if err == nil || !strings.Contains(err.Error(), "904") {
		t.Fatalf("expected 904 SASL failure error, got: %v", err)
	}

	// Must never send CAP END on SASL failure.
	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, line := range srv.received {
		if line == "CAP END" {
			t.Fatal("client sent CAP END after SASL failure!")
		}
	}
}

func TestClientTLSSASLMultiChunkIntegration(t *testing.T) {
	// Test both exact 400-byte base64 boundary (300 raw bytes) and >400-byte multi-chunk.
	cases := []struct {
		name string
		pw   string
	}{
		{name: "exact_400_b64", pw: strings.Repeat("E", 300-2-len("PaperclipsBot"))},
		{name: "multi_chunk_950_raw", pw: strings.Repeat("M", 950)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := newMockIRCServerOpts(t, mockOptions{useTLS: true})

			cfg := config.Default()
			cfg.ServerHost = "127.0.0.1"
			cfg.ServerPort = srv.port()
			cfg.UseTLS = true
			cfg.TLSInsecureSkipVerify = false
			cfg.RequireSASL = true
			cfg.Nick = "PaperclipsBot"
			cfg.SASLUsername = "PaperclipsBot"
			cfg.SASLPassword = tc.pw
			cfg.Channels = []string{"#paperclips"}
			cfg.FloodExempt = true
			cfg.Normalize()

			gotEvt := make(chan IncomingEvent, 1)
			cl := NewClient(cfg, nil, func(ev IncomingEvent) {
				gotEvt <- ev
			})
			cl.SetTLSConfig(srv.clientTLSConfig())

			ctx, cancel := context.WithCancel(context.Background())
			doneCh := make(chan struct{})
			go func() {
				_ = cl.Run(ctx)
				close(doneCh)
			}()

			select {
			case encoded := <-srv.authedCh:
				dec, err := base64.StdEncoding.DecodeString(encoded)
				if err != nil {
					t.Fatalf("decode reassembled SASL: %v", err)
				}
				want := "\x00PaperclipsBot\x00" + tc.pw
				if string(dec) != want {
					t.Fatalf("SASL payload mismatch: got len=%d want len=%d", len(dec), len(want))
				}
			case <-time.After(3 * time.Second):
				cancel()
				t.Fatal("timed out waiting for TLS multi-chunk SASL PLAIN handshake")
			}

			srv.sendCh <- "@account=alice :Alice!a@h PRIVMSG #paperclips :!start"
			select {
			case ev := <-gotEvt:
				if ev.Account != "alice" || ev.Text != "!start" {
					t.Fatalf("unexpected event: %+v", ev)
				}
			case <-time.After(3 * time.Second):
				cancel()
				t.Fatal("timed out waiting for PRIVMSG over TLS")
			}

			cancel()
			select {
			case qline := <-srv.quitCh:
				if !strings.HasPrefix(qline, "QUIT :") {
					t.Fatalf("unexpected QUIT line: %q", qline)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("expected graceful QUIT over TLS before close")
			}
			<-doneCh
		})
	}
}

func TestClientSASLTarpitTimeout(t *testing.T) {
	srv := newMockIRCServerOpts(t, mockOptions{tarpit: true})

	cfg := config.Default()
	cfg.ServerHost = "127.0.0.1"
	cfg.ServerPort = srv.port()
	cfg.UseTLS = false
	cfg.AllowInsecurePlaintextSASL = true
	cfg.RequireSASL = true
	cfg.Nick = "TarpitBot"
	cfg.SASLUsername = "TarpitBot"
	cfg.SASLPassword = "secret"
	cfg.Normalize()

	cl := NewClient(cfg, nil, nil)
	cl.SetSASLTimeout(150 * time.Millisecond)

	start := time.Now()
	err := cl.runSession(context.Background())
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("expected SASL timeout error, got: %v", err)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("SASL timeout took too long: %v", elapsed)
	}

	select {
	case <-srv.abortCh:
	case <-time.After(time.Second):
		t.Fatal("expected AUTHENTICATE * abort line on SASL timeout")
	}
}

func TestClientNoSASLWithCapReq(t *testing.T) {
	srv := newMockIRCServerOpts(t, mockOptions{noSASL: true})

	cfg := config.Default()
	cfg.ServerHost = "127.0.0.1"
	cfg.ServerPort = srv.port()
	cfg.UseTLS = false
	cfg.AllowInsecurePlaintextSASL = true
	cfg.RequireSASL = false
	cfg.Nick = "NoSASLBot"
	cfg.Channels = []string{"#paperclips"}
	cfg.Normalize()

	gotEvt := make(chan IncomingEvent, 1)
	cl := NewClient(cfg, nil, func(ev IncomingEvent) { gotEvt <- ev })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = cl.Run(ctx) }()

	// Wait until JOIN arrives (meaning 001 fired after CAP ACK -> CAP END).
	deadline := time.Now().Add(3 * time.Second)
	sawJoin := false
	var lines []string
	for time.Now().Before(deadline) {
		srv.mu.Lock()
		lines = append(lines[:0], srv.received...)
		srv.mu.Unlock()
		for _, l := range lines {
			if strings.HasPrefix(l, "JOIN #paperclips") {
				sawJoin = true
				break
			}
		}
		if sawJoin {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if !sawJoin {
		t.Fatalf("expected JOIN after CAP ACK -> CAP END, saw: %v", lines)
	}

	reqIdx, endIdx := -1, -1
	for i, l := range lines {
		if strings.HasPrefix(l, "CAP REQ ") && reqIdx < 0 {
			reqIdx = i
		}
		if l == "CAP END" && endIdx < 0 {
			endIdx = i
		}
	}
	if reqIdx < 0 || endIdx <= reqIdx {
		t.Fatalf("expected CAP REQ before CAP END, reqIdx=%d endIdx=%d lines=%v", reqIdx, endIdx, lines)
	}
}

func FuzzParseMessage(f *testing.F) {
	f.Add("@account=alice;msg=hi\\sthere :Alice!a@h PRIVMSG #chan :hello world\r\n")
	f.Add(":server 001 bot :welcome")
	f.Add("PING :token")
	f.Add("@")
	f.Add(":")
	f.Fuzz(func(t *testing.T, s string) {
		_, _ = ParseMessage(s)
	})
}

func FuzzFormatSafeLine(f *testing.F) {
	f.Add("NOTICE", "alice", "hello\r\nQUIT :evil\x01VERSION\x01world", 512, false)
	f.Add("PRIVMSG", "#paperclips", strings.Repeat("αβγ ", 50), 512, true)
	f.Fuzz(func(t *testing.T, cmd, target, text string, maxBytes int, allowFmt bool) {
		lines, err := FormatSafeLine(cmd, target, text, maxBytes, allowFmt)
		if err != nil {
			return
		}
		for _, l := range lines {
			if strings.ContainsAny(l, "\r\n\x00\x01") {
				t.Fatalf("unsafe control byte leaked into output: %q", l)
			}
		}
	})
}

func FuzzBuildSASLPlainChunks(f *testing.F) {
	f.Add("", "alice", "hunter2")
	f.Add("authz", "authc", strings.Repeat("x", 400))
	f.Add("", "bad\x00user", "pw")
	f.Fuzz(func(t *testing.T, authzid, authcid, password string) {
		chunks, err := BuildSASLPlainChunks(authzid, authcid, password)
		if err != nil {
			return
		}
		if len(chunks) == 0 {
			t.Fatal("expected at least 1 chunk")
		}
		for _, c := range chunks {
			if strings.ContainsAny(c, "\r\n\x00 ") {
				t.Fatalf("illegal byte in SASL chunk: %q", c)
			}
			if len(c) > 400 {
				t.Fatalf("SASL chunk exceeds 400 bytes: %d", len(c))
			}
		}
	})
}

