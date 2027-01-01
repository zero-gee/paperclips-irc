package bot

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"paperclips-irc/internal/config"
	"paperclips-irc/internal/irc"
	"paperclips-irc/internal/store"
)

func TestUnknownCommandSilent(t *testing.T) {
	cfg := config.Default()
	cfg.ServerHost = "irc.test"
	cfg.AuthMode = "account"
	cfg.PerUserBurst = 1
	cfg.Channels = []string{"#paperclips"}
	cfg.Normalize()

	st := store.NewShardedStore(100)
	snd := &captureSender{}
	r := NewRouter(cfg, st, snd, nil)
	now := time.Unix(1000, 0)

	for _, txt := range []string{"!weather NYC", "!seen bob", "!randomstuff"} {
		r.ProcessDirect(irc.IncomingEvent{Target: "#paperclips", Nick: "Anon", Account: "", Text: txt, Time: now})
	}
	if snd.count() != 0 {
		t.Fatalf("expected 0 replies for unknown commands, got %d (%q)", snd.count(), snd.last())
	}
	if rs := r.Stats(); rs.UnauthBlocked != 0 || rs.RateLimited != 0 {
		t.Fatalf("expected unknown commands to incur zero auth/rate-limit charges, got %+v", rs)
	}
}

func TestRateLimiterAccountNickIsolation(t *testing.T) {
	cfg := config.Default()
	cfg.ServerHost = "irc.test"
	cfg.AuthMode = "account"
	cfg.PerUserBurst = 2
	cfg.PerUserRatePerSec = 0.1
	cfg.Channels = []string{"#paperclips"}
	cfg.Normalize()

	st := store.NewShardedStore(100)
	snd := &captureSender{}
	r := NewRouter(cfg, st, snd, nil)
	now := time.Unix(1000, 0)

	// Unauthenticated user spoofing nick "alice" exhausts and flood-ignores nick bucket.
	for i := 0; i < 20; i++ {
		r.ProcessDirect(irc.IncomingEvent{Target: "#paperclips", Nick: "alice", Account: "", Text: "!start", Time: now})
	}

	// Real authenticated account "alice" must NOT be affected.
	r.ProcessDirect(irc.IncomingEvent{Target: "#paperclips", Nick: "RealAlice", Account: "alice", Text: "!start", Time: now})
	if !strings.Contains(snd.last(), "Welcome to Universal Paperclips") {
		t.Fatalf("expected authenticated alice to succeed despite spoofed nick flood, got %q", snd.last())
	}
}

func TestPrefsReplyChannel(t *testing.T) {
	cfg := config.Default()
	cfg.ServerHost = "irc.test"
	cfg.AuthMode = "account"
	cfg.ReplyMode = "notice"
	cfg.PerUserBurst = 10
	cfg.Channels = []string{"#paperclips"}
	cfg.Normalize()

	st := store.NewShardedStore(100)
	snd := &captureSender{}
	r := NewRouter(cfg, st, snd, nil)
	now := time.Unix(1000, 0)

	r.ProcessDirect(irc.IncomingEvent{Target: "#paperclips", Nick: "Alice", Account: "alice", Text: "!start", Time: now})
	if !strings.HasPrefix(snd.last(), "NOTICE Alice :") {
		t.Fatalf("expected default NOTICE reply, got %q", snd.last())
	}
	r.ProcessDirect(irc.IncomingEvent{Target: "#paperclips", Nick: "Alice", Account: "alice", Text: "!prefs reply channel", Time: now})
	if !strings.HasPrefix(snd.last(), "PRIVMSG #paperclips :") {
		t.Fatalf("expected channel PRIVMSG reply after !prefs reply channel, got %q", snd.last())
	}
}

func TestEndToEndBotWithTLSMockServer(t *testing.T) {
	// Generate in-memory CA + server TLS cert.
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)

	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{
		MinVersion:   tls.VersionTLS12,
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: priv}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	repliesCh := make(chan string, 16)
	quitCh := make(chan string, 1)
	readyCh := make(chan struct{})
	injectCh := make(chan string, 16)

	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		var wmu sync.Mutex
		write := func(l string) {
			wmu.Lock()
			_, _ = conn.Write([]byte(l + "\r\n"))
			wmu.Unlock()
		}
		go func() {
			for l := range injectCh {
				write(l)
			}
		}()

		r := bufio.NewReader(conn)
		for {
			line, err := r.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case strings.HasPrefix(line, "CAP LS"):
				write(":mock.irc CAP * LS :sasl=PLAIN account-tag extended-join")
			case strings.HasPrefix(line, "CAP REQ "):
				write(":mock.irc CAP * ACK :" + strings.TrimPrefix(line, "CAP REQ :"))
			case line == "AUTHENTICATE PLAIN":
				write("AUTHENTICATE +")
			case strings.HasPrefix(line, "AUTHENTICATE ") && line != "AUTHENTICATE *":
				write(":mock.irc 903 PaperclipsBot :SASL ok")
			case line == "CAP END":
				write(":mock.irc 001 PaperclipsBot :Welcome")
			case strings.HasPrefix(line, "JOIN "):
				close(readyCh)
			case strings.HasPrefix(line, "NOTICE ") || strings.HasPrefix(line, "PRIVMSG "):
				repliesCh <- line
			case strings.HasPrefix(line, "QUIT"):
				quitCh <- line
				return
			}
		}
	}()
	defer close(injectCh)

	dataDir := t.TempDir()
	cfg := config.Default()
	cfg.ServerHost = "127.0.0.1"
	cfg.ServerPort = ln.Addr().(*net.TCPAddr).Port
	cfg.UseTLS = true
	cfg.RequireSASL = true
	cfg.SASLUsername = "PaperclipsBot"
	cfg.SASLPassword = "e2e-password"
	cfg.Channels = []string{"#paperclips"}
	cfg.FloodExempt = true
	cfg.PerUserBurst = 10
	cfg.DataDir = dataDir
	cfg.Normalize()

	st := store.NewShardedStore(5000)
	var router *Router
	cl := irc.NewClient(cfg, nil, func(ev irc.IncomingEvent) {
		router.Enqueue(ev)
	})
	cl.SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12, ServerName: "127.0.0.1", RootCAs: pool})
	router = NewRouter(cfg, st, cl, nil)

	ctx, cancel := context.WithCancel(context.Background())
	router.Start(ctx)
	doneCh := make(chan struct{})
	go func() {
		_ = cl.Run(ctx)
		close(doneCh)
	}()

	select {
	case <-readyCh:
	case <-time.After(3 * time.Second):
		cancel()
		t.Fatal("timed out waiting for E2E TLS bot to join channel")
	}

	cmds := []string{"!start", "!clip 25", "!price 0.20", "!status", "!top"}
	for _, c := range cmds {
		injectCh <- "@account=alice :Alice!a@h PRIVMSG #paperclips :" + c
	}

	got := make([]string, 0, len(cmds))
	timeout := time.After(3 * time.Second)
	for len(got) < len(cmds) {
		select {
		case r := <-repliesCh:
			got = append(got, r)
		case <-timeout:
			cancel()
			t.Fatalf("timed out waiting for E2E replies; got %d/%d: %v", len(got), len(cmds), got)
		}
	}

	// Verify strict per-player FIFO ordering with zero races.
	if !strings.Contains(got[0], "Welcome to Universal Paperclips") {
		t.Errorf("got[0] expected Welcome, got %q", got[0])
	}
	if !strings.Contains(got[1], "+25 clip") {
		t.Errorf("got[1] expected +25 clip, got %q", got[1])
	}
	if !strings.Contains(got[2], "Price set to $0.20") {
		t.Errorf("got[2] expected Price set to $0.20, got %q", got[2])
	}
	if !strings.Contains(got[3], "Clips:25") || !strings.Contains(got[3], "@$:0.20") {
		t.Errorf("got[3] expected Clips:25 and @$:0.20, got %q", got[3])
	}

	cancel()
	select {
	case <-quitCh:
	case <-time.After(3 * time.Second):
		t.Fatal("expected QUIT over TLS on shutdown")
	}
	<-doneCh
	router.Wait()

	if err := st.Save(dataDir); err != nil {
		t.Fatalf("save: %v", err)
	}
	st2 := store.NewShardedStore(5000)
	loaded, _, err := st2.Load(dataDir)
	if err != nil || loaded != 1 {
		t.Fatalf("expected reloaded player count 1, got %d err=%v", loaded, err)
	}
}

func TestStress5000PlayersConcurrent(t *testing.T) {
	now := int64(1700000000)
	st := seed5000(t, now)
	cfg := config.Default()
	cfg.ServerHost = "irc.stress"
	cfg.PerUserBurst = 1000
	cfg.PerUserRatePerSec = 1000
	cfg.Normalize()

	snd := &captureSender{}
	r := NewRouter(cfg, st, snd, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.Start(ctx)

	dir := t.TempDir()
	var wg sync.WaitGroup

	// Concurrent command workers hammering 5,000 accounts.
	for w := 0; w < 4; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				id := (workerID*500 + i) % 5000
				cmd := "!clip 2"
				if i%4 == 0 {
					cmd = "!status"
				} else if i%7 == 0 {
					cmd = "!top"
				}
				r.Enqueue(irc.IncomingEvent{
					Target:  "#paperclips",
					Nick:    "Nick" + strconv.Itoa(id),
					Account: "p" + strconv.Itoa(id),
					Text:    cmd,
					Time:    time.Unix(now+int64(i%5), 0),
				})
			}
		}(w)
	}

	// Concurrent tick, leaderboard refresh, and snapshot saves.
	wg.Add(3)
	go func() {
		defer wg.Done()
		for i := 1; i <= 3; i++ {
			st.TickActiveWindow(now+int64(i*5), now-600)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 3; i++ {
			st.RefreshLeaderboard(now+5, now-600)
		}
	}()
	go func() {
		defer wg.Done()
		for i := 0; i < 2; i++ {
			if err := st.Save(dir); err != nil {
				t.Errorf("concurrent Save failed: %v", err)
			}
		}
	}()

	wg.Wait()
	// Allow router workers to drain briefly before cancel.
	time.Sleep(50 * time.Millisecond)
	cancel()
	r.Wait()

	// Final save and reload verification.
	if err := st.Save(dir); err != nil {
		t.Fatalf("final save: %v", err)
	}
	st2 := store.NewShardedStore(5000)
	loaded, _, err := st2.Load(dir)
	if err != nil || loaded != 5000 {
		t.Fatalf("expected 5000 players reloaded after stress test, got %d err=%v", loaded, err)
	}
}
