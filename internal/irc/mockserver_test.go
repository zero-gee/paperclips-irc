package irc

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"
)

type mockOptions struct {
	useTLS   bool
	failSASL bool
	noSASL   bool
	tarpit   bool // stall silently after CAP ACK :sasl
}

// mockIRCServer simulates an IRCv3 server supporting optional TLS 1.2+/1.3,
// CAP LS 302, multi-chunk SASL PLAIN reassembly, account-tag, extended-join,
// account-notify, and PING/PONG.
type mockIRCServer struct {
	ln       net.Listener
	certPool *x509.CertPool
	opts     mockOptions

	mu       sync.Mutex
	received []string

	done     chan struct{}
	sendCh   chan string
	authedCh chan string
	quitCh   chan string
	abortCh  chan struct{}
	wg       sync.WaitGroup
}

func generateTestTLSConfig(t *testing.T) (*tls.Config, *x509.CertPool) {
	t.Helper()
	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("ecdsa key: %v", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 62))
	if err != nil {
		t.Fatalf("serial: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "127.0.0.1"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		KeyUsage:              x509.KeyUsageKeyEncipherment | x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create cert: %v", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatalf("parse cert: %v", err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	tlsCfg := &tls.Config{
		MinVersion: tls.VersionTLS12,
		Certificates: []tls.Certificate{
			{Certificate: [][]byte{der}, PrivateKey: priv},
		},
	}
	return tlsCfg, pool
}

func newMockIRCServer(t *testing.T, failSASL, noSASL bool) *mockIRCServer {
	return newMockIRCServerOpts(t, mockOptions{failSASL: failSASL, noSASL: noSASL})
}

func newMockIRCServerOpts(t *testing.T, opts mockOptions) *mockIRCServer {
	t.Helper()
	var (
		ln   net.Listener
		pool *x509.CertPool
		err  error
	)
	if opts.useTLS {
		var tlsCfg *tls.Config
		tlsCfg, pool = generateTestTLSConfig(t)
		ln, err = tls.Listen("tcp", "127.0.0.1:0", tlsCfg)
	} else {
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	s := &mockIRCServer{
		ln:       ln,
		certPool: pool,
		opts:     opts,
		done:     make(chan struct{}),
		sendCh:   make(chan string, 64),
		authedCh: make(chan string, 4),
		quitCh:   make(chan string, 4),
		abortCh:  make(chan struct{}, 4),
	}
	s.wg.Add(1)
	go s.acceptLoop()
	t.Cleanup(func() {
		close(s.done)
		_ = ln.Close()
		s.wg.Wait()
	})
	return s
}

func (s *mockIRCServer) port() int {
	return s.ln.Addr().(*net.TCPAddr).Port
}

func (s *mockIRCServer) clientTLSConfig() *tls.Config {
	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: "127.0.0.1",
		RootCAs:    s.certPool,
	}
}

func (s *mockIRCServer) acceptLoop() {
	defer s.wg.Done()
	conn, err := s.ln.Accept()
	if err != nil {
		return
	}
	defer conn.Close()

	var writeMu sync.Mutex
	write := func(line string) {
		writeMu.Lock()
		_, _ = conn.Write([]byte(line + "\r\n"))
		writeMu.Unlock()
	}

	stopSender := make(chan struct{})
	defer close(stopSender)
	go func() {
		for {
			select {
			case <-s.done:
				return
			case <-stopSender:
				return
			case line := <-s.sendCh:
				write(line)
			}
		}
	}()

	nick := "PaperclipsBot"
	registered := false
	var saslBuf strings.Builder
	awaitingSASL := false

	r := bufio.NewReader(conn)
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		line = strings.TrimRight(line, "\r\n")
		s.mu.Lock()
		s.received = append(s.received, line)
		s.mu.Unlock()

		switch {
		case strings.HasPrefix(line, "CAP LS"):
			if s.opts.noSASL {
				write(":mock.irc CAP * LS :account-tag extended-join")
			} else {
				write(":mock.irc CAP * LS * :multi-prefix server-time")
				write(":mock.irc CAP * LS :sasl=PLAIN,EXTERNAL account-tag extended-join account-notify")
			}
		case strings.HasPrefix(line, "CAP REQ "):
			caps := strings.TrimPrefix(line, "CAP REQ :")
			write(":mock.irc CAP * ACK :" + caps)
		case line == "AUTHENTICATE PLAIN":
			if s.opts.tarpit {
				// Stall intentionally until client sends AUTHENTICATE * or closes.
				continue
			}
			awaitingSASL = true
			saslBuf.Reset()
			write("AUTHENTICATE +")
		case line == "AUTHENTICATE *":
			awaitingSASL = false
			saslBuf.Reset()
			select {
			case s.abortCh <- struct{}{}:
			default:
			}
		case awaitingSASL && strings.HasPrefix(line, "AUTHENTICATE "):
			chunk := strings.TrimPrefix(line, "AUTHENTICATE ")
			if chunk == "+" {
				awaitingSASL = false
			} else {
				saslBuf.WriteString(chunk)
				if len(chunk) < 400 {
					awaitingSASL = false
				}
			}
			if !awaitingSASL {
				full := saslBuf.String()
				saslBuf.Reset()
				if s.opts.failSASL {
					write(":mock.irc 904 " + nick + " :SASL authentication failed")
				} else {
					write(":mock.irc 900 " + nick + " " + nick + "!p@h " + nick + " :You are now logged in")
					write(":mock.irc 903 " + nick + " :SASL authentication successful")
					select {
					case s.authedCh <- full:
					default:
					}
				}
			}
		case strings.HasPrefix(line, "NICK "):
			nick = strings.TrimPrefix(line, "NICK ")
		case line == "CAP END":
			if !registered {
				registered = true
				write(":mock.irc 001 " + nick + " :Welcome to MockIRC")
				write(":mock.irc 005 " + nick + " LINELEN=512 BOT=B :are supported by this server")
			}
		case strings.HasPrefix(line, "PING "):
			arg := strings.TrimPrefix(line, "PING :")
			write(":mock.irc PONG mock.irc :" + arg)
		case strings.HasPrefix(line, "QUIT"):
			select {
			case s.quitCh <- line:
			default:
			}
			return
		}
	}
}
