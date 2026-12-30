package probe

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/binary"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync"
	"testing"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/maeneko/senboost/internal/contract"
)

func closedTCPAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func startQUICServer(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "senboost-probe-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert := tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
	ln, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"h3"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		for {
			conn, err := ln.Accept(ctx)
			if err != nil {
				return
			}
			go func() {
				<-conn.Context().Done()
			}()
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = ln.Close()
	})
	return ln.Addr().String()
}

func startSTUNServer(t *testing.T, wrongTxID bool) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			n, addr, err := pc.ReadFrom(buf)
			if err != nil {
				return
			}
			if n < stunHeaderSize {
				continue
			}
			if binary.BigEndian.Uint16(buf[0:2]) != stunBindingRequest ||
				binary.BigEndian.Uint32(buf[4:8]) != stunMagicCookie {
				continue
			}
			resp := make([]byte, stunHeaderSize)
			binary.BigEndian.PutUint16(resp[0:2], stunBindingResponse)
			binary.BigEndian.PutUint32(resp[4:8], stunMagicCookie)
			if !wrongTxID {
				copy(resp[8:20], buf[8:20])
			}
			_, _ = pc.WriteTo(resp, addr)
		}
	}()
	return pc.LocalAddr().String()
}

func discardUDPAddr(t *testing.T) string {
	t.Helper()
	pc, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pc.Close() })
	go func() {
		buf := make([]byte, 512)
		for {
			if _, _, err := pc.ReadFrom(buf); err != nil {
				return
			}
		}
	}()
	return pc.LocalAddr().String()
}

func TestDefaultSuiteTargetsAndOrder(t *testing.T) {
	def := DefaultTargets()
	if def.TLSYoutubeAddr != "www.youtube.com:443" || def.TLSDiscordAddr != "discord.com:443" ||
		def.TLSCloudflareAddr != "cloudflare-dns.com:443" ||
		def.HTTPDiscordAddr != "discord.com:80" ||
		def.QUICYoutubeAddr != "www.youtube.com:443" || def.STUNAddr != "stun.l.google.com:19302" {
		t.Fatalf("unexpected default targets: %+v", def)
	}
	if got := DefaultSuite(DefaultConfig()).Count(); got != 6 {
		t.Fatalf("suite count = %d, want 6", got)
	}
	if got := DefaultSuite(Config{}).Count(); got != 6 {
		t.Fatalf("suite count with empty config = %d, want 6", got)
	}
}

func TestDefaultSuiteRunsAgainstLocalServers(t *testing.T) {
	tlsSrv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(tlsSrv.Close)
	httpSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(httpSrv.Close)

	tlsAddr := tlsSrv.Listener.Addr().String()
	cfg := Config{
		Targets: Targets{
			TLSYoutubeAddr:    tlsAddr,
			TLSDiscordAddr:    tlsAddr,
			TLSCloudflareAddr: tlsAddr,
			HTTPDiscordAddr:   httpSrv.Listener.Addr().String(),
			QUICYoutubeAddr:   startQUICServer(t),
			STUNAddr:          startSTUNServer(t, false),
		},
		Timeout: 3 * time.Second,
	}
	results := DefaultSuite(cfg).Run(context.Background())
	if len(results) != 6 {
		t.Fatalf("results = %d, want 6", len(results))
	}
	want := []struct {
		id    string
		class contract.ProbeClass
		label string
	}{
		{IDTLSYoutube, contract.ProbeClassTLS, LabelTLSYoutube},
		{IDTLSDiscord, contract.ProbeClassTLS, LabelTLSDiscord},
		{IDTLSCloudflare, contract.ProbeClassTLS, LabelTLSCloudflare},
		{IDHTTPDiscord, contract.ProbeClassHTTP, LabelHTTPDiscord},
		{IDQUICYoutube, contract.ProbeClassQUIC, LabelQUICYoutube},
		{IDSTUN, contract.ProbeClassSTUN, LabelSTUN},
	}
	for i, w := range want {
		got := results[i]
		if got.ID != w.id || got.Class != w.class || got.Label != w.label {
			t.Errorf("result[%d] = %s/%s/%q, want %s/%s/%q", i, got.ID, got.Class, got.Label, w.id, w.class, w.label)
		}
		if !got.OK || got.Skipped {
			t.Errorf("result[%d] (%s) = not OK: %+v", i, got.ID, got)
		}
		if got.Detail != "" {
			t.Errorf("result[%d] detail = %q, want empty on success", i, got.Detail)
		}
	}
}

func TestTLSCheckerFailureDetails(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	t.Run("connection refused", func(t *testing.T) {
		res := tlsChecker(IDTLSYoutube, LabelTLSYoutube, closedTCPAddr(t), "www.youtube.com")(ctx)
		if res.OK {
			t.Fatalf("check passed against closed port: %+v", res)
		}
		if res.Detail != "соединение отклонено" {
			t.Fatalf("detail = %q, want %q", res.Detail, "соединение отклонено")
		}
	})

	t.Run("connection closed during handshake", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}()
		res := tlsChecker(IDTLSYoutube, LabelTLSYoutube, ln.Addr().String(), "www.youtube.com")(ctx)
		if res.OK || res.Detail != "соединение сброшено" {
			t.Fatalf("result = %+v, want detail %q", res, "соединение сброшено")
		}
	})

	t.Run("garbage response", func(t *testing.T) {
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				return
			}
			_, _ = conn.Write([]byte("definitely not http\r\n"))
			_ = conn.Close()
		}))
		defer srv.Close()
		res := tlsChecker(IDTLSYoutube, LabelTLSYoutube, srv.Listener.Addr().String(), "www.youtube.com")(ctx)
		if res.OK || res.Detail != "некорректный ответ" {
			t.Fatalf("result = %+v, want detail %q", res, "некорректный ответ")
		}
	})
}

func TestHTTPChecker(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	t.Run("success accepts any status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Host != "discord.com" {
				t.Errorf("Host header = %q, want discord.com", r.Host)
			}
			w.WriteHeader(http.StatusNotFound)
		}))
		defer srv.Close()
		res := httpChecker(IDHTTPDiscord, LabelHTTPDiscord, srv.Listener.Addr().String(), "discord.com")(ctx)
		if !res.OK || res.Class != contract.ProbeClassHTTP || res.ID != IDHTTPDiscord {
			t.Fatalf("result = %+v, want OK http check", res)
		}
	})

	t.Run("refused", func(t *testing.T) {
		res := httpChecker(IDHTTPDiscord, LabelHTTPDiscord, closedTCPAddr(t), "discord.com")(ctx)
		if res.OK || res.Detail != "соединение отклонено" {
			t.Fatalf("result = %+v, want refused", res)
		}
	})

	t.Run("garbage response", func(t *testing.T) {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer ln.Close()
		go func() {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			defer conn.Close()
			r := bufio.NewReader(conn)
			_, _ = r.ReadString('\n')
			_, _ = conn.Write([]byte("nope\r\n"))
		}()
		res := httpChecker(IDHTTPDiscord, LabelHTTPDiscord, ln.Addr().String(), "discord.com")(ctx)
		if res.OK || res.Detail != "некорректный ответ" {
			t.Fatalf("result = %+v, want invalid response", res)
		}
	})
}

func TestQUICChecker(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		res := quicChecker(IDQUICYoutube, LabelQUICYoutube, startQUICServer(t), "www.youtube.com")(ctx)
		if !res.OK || res.ID != IDQUICYoutube || res.Class != contract.ProbeClassQUIC {
			t.Fatalf("result = %+v, want OK quic check", res)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		res := quicChecker(IDQUICYoutube, LabelQUICYoutube, discardUDPAddr(t), "www.youtube.com")(ctx)
		if res.OK || res.Detail != "таймаут" {
			t.Fatalf("result = %+v, want timeout", res)
		}
	})
}

func TestSTUNChecker(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		res := stunChecker(IDSTUN, LabelSTUN, startSTUNServer(t, false))(ctx)
		if !res.OK || res.ID != IDSTUN || res.Class != contract.ProbeClassSTUN {
			t.Fatalf("result = %+v, want OK stun check", res)
		}
	})

	t.Run("wrong transaction id", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		res := stunChecker(IDSTUN, LabelSTUN, startSTUNServer(t, true))(ctx)
		if res.OK || res.Detail != "некорректный ответ STUN" {
			t.Fatalf("result = %+v, want bad stun response", res)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		res := stunChecker(IDSTUN, LabelSTUN, discardUDPAddr(t))(ctx)
		if res.OK || res.Detail != "таймаут" {
			t.Fatalf("result = %+v, want timeout", res)
		}
	})
}

func TestSuiteRunsConcurrentlyAndKeepsOrder(t *testing.T) {
	release := make(chan struct{})
	both := sync.WaitGroup{}
	both.Add(2)
	specs := []Spec{
		{
			ID: "slow", Class: contract.ProbeClassTLS, Label: "slow",
			Run: func(ctx context.Context) contract.ProbeCheckResult {
				both.Done()
				select {
				case <-release:
					return contract.ProbeCheckResult{OK: true}
				case <-ctx.Done():
					return contract.ProbeCheckResult{Detail: "таймаут"}
				}
			},
		},
		{
			ID: "fast", Class: contract.ProbeClassHTTP, Label: "fast",
			Run: func(ctx context.Context) contract.ProbeCheckResult {
				both.Done()
				<-release
				return contract.ProbeCheckResult{OK: true}
			},
		},
	}
	done := make(chan []contract.ProbeCheckResult, 1)
	go func() {
		done <- NewSuite(specs, 2*time.Second).Run(context.Background())
	}()
	// Both checks must enter their bodies before either returns; otherwise
	// they would run sequentially and both.Wait would block.
	waitDone := make(chan struct{})
	go func() {
		both.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(time.Second):
		t.Fatal("checks did not run concurrently")
	}
	close(release)
	results := <-done
	if len(results) != 2 {
		t.Fatalf("results = %d, want 2", len(results))
	}
	if results[0].ID != "slow" || results[1].ID != "fast" {
		t.Fatalf("order = %s, %s; want slow, fast", results[0].ID, results[1].ID)
	}
	for _, res := range results {
		if !res.OK {
			t.Errorf("result %s not OK: %+v", res.ID, res)
		}
	}
}

func TestSuiteRunWithProgress(t *testing.T) {
	const n = 6
	releases := make([]chan struct{}, n)
	specs := make([]Spec, n)
	for i := 0; i < n; i++ {
		releases[i] = make(chan struct{})
		idx := i
		specs[i] = Spec{
			ID:    fmt.Sprintf("s%d", idx),
			Class: contract.ProbeClassTLS,
			Label: fmt.Sprintf("S%d", idx),
			Run: func(ctx context.Context) contract.ProbeCheckResult {
				<-releases[idx]
				return contract.ProbeCheckResult{OK: true}
			},
		}
	}
	type progress struct{ completed, total int }
	var mu sync.Mutex
	var got []progress
	onProgress := func(completed, total int) {
		mu.Lock()
		got = append(got, progress{completed, total})
		mu.Unlock()
	}
	done := make(chan []contract.ProbeCheckResult, 1)
	go func() {
		done <- NewSuite(specs, 2*time.Second).RunWithProgress(context.Background(), onProgress)
	}()
	waitProgress := func(want int) {
		deadline := time.Now().Add(time.Second)
		for time.Now().Before(deadline) {
			mu.Lock()
			n := len(got)
			mu.Unlock()
			if n >= want {
				return
			}
			time.Sleep(2 * time.Millisecond)
		}
		t.Fatalf("progress count did not reach %d", want)
	}
	// Release checks in waves so callbacks come from different goroutines.
	close(releases[2])
	close(releases[5])
	waitProgress(2)
	close(releases[0])
	close(releases[4])
	waitProgress(4)
	close(releases[1])
	close(releases[3])
	results := <-done

	if len(results) != n {
		t.Fatalf("results = %d, want %d", len(results), n)
	}
	for i := 0; i < n; i++ {
		if results[i].ID != fmt.Sprintf("s%d", i) || !results[i].OK {
			t.Errorf("results[%d] = %+v, want s%d OK", i, results[i], i)
		}
	}
	if len(got) != n {
		t.Fatalf("progress callbacks = %d, want %d: %+v", len(got), n, got)
	}
	for i, p := range got {
		if p.completed != i+1 || p.total != n {
			t.Errorf("progress[%d] = %d/%d, want %d/%d", i, p.completed, p.total, i+1, n)
		}
	}
}

func TestSuiteAppliesPerCheckTimeout(t *testing.T) {
	specs := []Spec{{
		ID: "hang", Class: contract.ProbeClassTLS, Label: "hang",
		Run: func(ctx context.Context) contract.ProbeCheckResult {
			<-ctx.Done()
			return contract.ProbeCheckResult{Detail: detailFor(ctx.Err())}
		},
	}}
	start := time.Now()
	results := NewSuite(specs, 80*time.Millisecond).Run(context.Background())
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("check took %v, want bounded", elapsed)
	}
	if len(results) != 1 || results[0].OK || results[0].Detail != "таймаут" {
		t.Fatalf("results = %+v, want timeout failure", results)
	}
}

func TestDetailFor(t *testing.T) {
	cases := []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "таймаут"},
		{errors.New("dial tcp: connect: connection refused"), "соединение отклонено"},
		{errors.New("dial tcp: connectex: No connection could be made because the target machine actively refused it."), "соединение отклонено"},
		{errors.New("read: connection reset by peer"), "соединение сброшено"},
		{errors.New("wsarecv: An existing connection was forcibly closed by the remote host."), "соединение сброшено"},
		{errors.New("wsarecv: An established connection was aborted by the software in your host machine."), "соединение сброшено"},
		{errors.New("read: EOF"), "соединение сброшено"},
		{errors.New("lookup www.youtube.com: no such host"), "DNS не отвечает"},
		{errors.New("connect: network is unreachable"), "сеть недоступна"},
		{errors.New("read udp 10.0.0.2:41000->142.250.0.1:19302: recvfrom: no route to host"), "нет маршрута"},
		{errors.New("something odd"), "нет соединения"},
	}
	for _, tc := range cases {
		if got := detailFor(tc.err); got != tc.want {
			t.Errorf("detailFor(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
}

func TestSTUNPacketValidation(t *testing.T) {
	var txID [12]byte
	txID[0] = 7
	req := buildSTUNRequest(txID)
	if len(req) != stunHeaderSize {
		t.Fatalf("request length = %d", len(req))
	}
	if binary.BigEndian.Uint16(req[0:2]) != stunBindingRequest ||
		binary.BigEndian.Uint32(req[4:8]) != stunMagicCookie || req[8] != 7 {
		t.Fatalf("unexpected request bytes: %x", req)
	}

	resp := make([]byte, stunHeaderSize)
	binary.BigEndian.PutUint16(resp[0:2], stunBindingResponse)
	binary.BigEndian.PutUint32(resp[4:8], stunMagicCookie)
	copy(resp[8:20], txID[:])
	if !isSTUNBindingSuccess(resp, txID) {
		t.Fatal("valid response rejected")
	}
	resp[0] = 0x02
	if isSTUNBindingSuccess(resp, txID) {
		t.Fatal("wrong message type accepted")
	}
	resp[0] = 0x01
	resp[8] ^= 0xff
	if isSTUNBindingSuccess(resp, txID) {
		t.Fatal("wrong transaction id accepted")
	}
}

func TestValidHTTPStatus(t *testing.T) {
	for _, line := range []string{"HTTP/1.1 200 OK", "HTTP/1.0 302 Found", "HTTP/1.1 404 Not Found"} {
		if !validHTTPStatus(line) {
			t.Errorf("validHTTPStatus(%q) = false", line)
		}
	}
	for _, line := range []string{"HTTP/1.1", "HTTP/1.1 20 OK", "HTTP/1.1 abc OK", "SSH-2.0-OpenSSH", ""} {
		if validHTTPStatus(line) {
			t.Errorf("validHTTPStatus(%q) = true", line)
		}
	}
}

func TestSTUNCheckerFallsBackToNextAddress(t *testing.T) {
	server := startSTUNServer(t, false)
	_, port, err := net.SplitHostPort(server)
	if err != nil {
		t.Fatal(err)
	}
	origTimeout, origResolve := stunAttemptTimeout, resolveSTUNHost
	stunAttemptTimeout = 100 * time.Millisecond
	resolveSTUNHost = func(context.Context, string) ([]net.IP, error) {
		// A documentation IPv6 address that cannot answer, then the real
		// server: the checker must move on after the first attempt fails.
		return []net.IP{net.ParseIP("2001:db8::1"), net.ParseIP("127.0.0.1")}, nil
	}
	t.Cleanup(func() { stunAttemptTimeout, resolveSTUNHost = origTimeout, origResolve })

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	res := stunChecker(IDSTUN, LabelSTUN, net.JoinHostPort("stun.example.test", port))(ctx)
	if !res.OK || res.Detail != "" {
		t.Fatalf("result = %+v, want OK after trying the next address", res)
	}
}

func TestSTUNCheckerInvalidReplyDoesNotFailOver(t *testing.T) {
	bad := startSTUNServer(t, true)
	origResolve := resolveSTUNHost
	resolveSTUNHost = func(context.Context, string) ([]net.IP, error) {
		return []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("127.0.0.2")}, nil
	}
	t.Cleanup(func() { resolveSTUNHost = origResolve })

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	start := time.Now()
	res := stunChecker(IDSTUN, LabelSTUN, bad)(ctx)
	if res.OK || res.Detail != "некорректный ответ STUN" {
		t.Fatalf("result = %+v, want invalid-reply failure", res)
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Fatalf("invalid reply took %v, want immediate stop without failover", elapsed)
	}
}

func TestSTUNAddressOrderIPv4First(t *testing.T) {
	addrs := []netip.Addr{
		netip.MustParseAddr("2001:db8::1"),
		netip.MustParseAddr("::ffff:192.0.2.10"),
		netip.MustParseAddr("192.0.2.20"),
		netip.MustParseAddr("192.0.2.20"),
		netip.MustParseAddr("2001:db8::1"),
	}
	ips := orderSTUNAddrs(addrs)
	want := []string{"192.0.2.10", "192.0.2.20", "2001:db8::1"}
	if len(ips) != len(want) {
		t.Fatalf("orderSTUNAddrs = %v, want %v", ips, want)
	}
	for i := range want {
		if ips[i].String() != want[i] {
			t.Fatalf("orderSTUNAddrs = %v, want %v", ips, want)
		}
	}
}

func TestSTUNHostIPsLiteral(t *testing.T) {
	ips, err := defaultSTUNHostIPs(context.Background(), "::ffff:127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if len(ips) != 1 || ips[0].String() != "127.0.0.1" || ips[0].To4() == nil {
		t.Fatalf("defaultSTUNHostIPs = %v, want unmapped 127.0.0.1", ips)
	}
}

type stunStep struct {
	data []byte
	err  error
}

// scriptedSTUNConn replays pre-set Read results so tests can inject an
// asynchronous ICMP error before the real STUN reply.
type scriptedSTUNConn struct {
	steps []stunStep
	read  int
}

func (c *scriptedSTUNConn) Write(p []byte) (int, error) { return len(p), nil }

func (c *scriptedSTUNConn) Read(p []byte) (int, error) {
	if c.read >= len(c.steps) {
		return 0, errors.New("scripted conn: no more steps")
	}
	step := c.steps[c.read]
	c.read++
	if step.err != nil {
		return 0, step.err
	}
	return copy(p, step.data), nil
}

func stunReplyFor(txID [12]byte) []byte {
	msg := make([]byte, stunHeaderSize)
	binary.BigEndian.PutUint16(msg[0:2], stunBindingResponse)
	binary.BigEndian.PutUint32(msg[4:8], stunMagicCookie)
	copy(msg[8:20], txID[:])
	return msg
}

func TestSTUNExchangeRetriesAfterAsyncICMPError(t *testing.T) {
	var txID [12]byte
	txID[0] = 9
	conn := &scriptedSTUNConn{steps: []stunStep{
		{err: errors.New("read udp 10.0.0.2:41000->142.250.0.1:19302: recvfrom: no route to host")},
		{err: errors.New("read udp 10.0.0.2:41000->142.250.0.1:19302: recvfrom: no route to host")},
		{data: stunReplyFor(txID)},
	}}
	ok, detail, final := exchangeSTUNOnConn(context.Background(), conn, txID)
	if !ok || detail != "" || final {
		t.Fatalf("exchangeSTUNOnConn = (%v, %q, %v), want OK after async ICMP errors", ok, detail, final)
	}
	if conn.read != 3 {
		t.Fatalf("reads = %d, want 3", conn.read)
	}
}

func TestSTUNExchangeKeepsRefusedFinal(t *testing.T) {
	var txID [12]byte
	conn := &scriptedSTUNConn{steps: []stunStep{
		{err: errors.New("read udp 10.0.0.2:41000->142.250.0.1:19302: recvfrom: connection refused")},
		{data: stunReplyFor(txID)},
	}}
	ok, detail, final := exchangeSTUNOnConn(context.Background(), conn, txID)
	if ok || detail != "соединение отклонено" || final {
		t.Fatalf("exchangeSTUNOnConn = (%v, %q, %v), want refused detail", ok, detail, final)
	}
	if conn.read != 1 {
		t.Fatalf("reads = %d, want 1 (no retry after refusal)", conn.read)
	}
}

func TestSTUNExchangeInvalidReplyAfterICMPErrorIsFinal(t *testing.T) {
	var txID [12]byte
	txID[0] = 4
	bad := stunReplyFor(txID)
	bad[8] ^= 0xff
	conn := &scriptedSTUNConn{steps: []stunStep{
		{err: errors.New("read udp: recvfrom: no route to host")},
		{data: bad},
	}}
	ok, detail, final := exchangeSTUNOnConn(context.Background(), conn, txID)
	if ok || detail != "некорректный ответ STUN" || !final {
		t.Fatalf("exchangeSTUNOnConn = (%v, %q, %v), want final invalid reply", ok, detail, final)
	}
}

func TestSTUNExchangeBoundedOnPersistentICMPError(t *testing.T) {
	var txID [12]byte
	conn := &scriptedSTUNConn{}
	for i := 0; i < 1000; i++ {
		conn.steps = append(conn.steps, stunStep{err: errors.New("read udp: recvfrom: no route to host")})
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	ok, detail, final := exchangeSTUNOnConn(ctx, conn, txID)
	if ok || detail != "таймаут" || final {
		t.Fatalf("exchangeSTUNOnConn = (%v, %q, %v), want timeout", ok, detail, final)
	}
	if conn.read == 0 || conn.read > 20 {
		t.Fatalf("reads = %d, want throttled retries before the deadline", conn.read)
	}
}
