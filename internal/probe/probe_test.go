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
