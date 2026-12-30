package probe

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/netip"
	"strings"
	"time"

	"github.com/quic-go/quic-go"

	"github.com/maeneko/senboost/internal/contract"
)

const (
	stunHeaderSize      = 20
	stunMagicCookie     = 0x2112A442
	stunBindingRequest  = 0x0001
	stunBindingResponse = 0x0101
	probeUserAgent      = "SenBoost-probe"
)

var errInvalidResponse = errors.New("invalid response")

// detailFor maps network errors to the short Russian phrase shown under the
// check. It stays deliberately coarse: the card has one line per check.
func detailFor(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "таймаут"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "таймаут"
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "timeout"),
		strings.Contains(msg, "deadline"),
		strings.Contains(msg, "no recent network activity"),
		strings.Contains(msg, "handshake did not complete"):
		return "таймаут"
	case strings.Contains(msg, "network is unreachable"):
		return "сеть недоступна"
	case strings.Contains(msg, "no route to host"):
		return "нет маршрута"
	case strings.Contains(msg, "connection refused"),
		strings.Contains(msg, "actively refused"):
		return "соединение отклонено"
	case strings.Contains(msg, "connection reset"),
		strings.Contains(msg, "broken pipe"),
		strings.Contains(msg, "forcibly closed"),
		strings.Contains(msg, "aborted by the software"),
		strings.Contains(msg, "eof"),
		strings.Contains(msg, "closed"):
		return "соединение сброшено"
	case strings.Contains(msg, "no such host"),
		strings.Contains(msg, "server misbehaving"),
		strings.Contains(msg, "dns"):
		return "DNS не отвечает"
	default:
		return "нет соединения"
	}
}

func finish(res contract.ProbeCheckResult, start time.Time) contract.ProbeCheckResult {
	ms := time.Since(start).Milliseconds()
	if ms < 0 {
		ms = 0
	}
	res.LatencyMs = ms
	return res
}

func setConnDeadline(conn net.Conn, ctx context.Context) {
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
}

func readHTTPStatus(r *bufio.Reader) (string, error) {
	line, err := r.ReadString('\n')
	if err != nil {
		return "", err
	}
	line = strings.TrimRight(line, "\r\n")
	if !validHTTPStatus(line) {
		return "", errInvalidResponse
	}
	return line, nil
}

func validHTTPStatus(line string) bool {
	if !strings.HasPrefix(line, "HTTP/") {
		return false
	}
	fields := strings.Fields(line)
	if len(fields) < 2 || len(fields[1]) != 3 {
		return false
	}
	for _, r := range fields[1] {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func httpFailureDetail(err error) string {
	if errors.Is(err, errInvalidResponse) {
		return "некорректный ответ"
	}
	return detailFor(err)
}

// tlsChecker dials addr, performs a TLS handshake with serverName as SNI and
// reads the HTTP/1.1 status line of GET /. The certificate is not verified:
// this is a connectivity check, not a trust check.
func tlsChecker(id, label, addr, serverName string) Checker {
	return func(ctx context.Context) contract.ProbeCheckResult {
		res := contract.ProbeCheckResult{ID: id, Class: contract.ProbeClassTLS, Label: label}
		start := time.Now()
		var dialer net.Dialer
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			res.Detail = detailFor(err)
			return finish(res, start)
		}
		defer conn.Close()
		setConnDeadline(conn, ctx)

		tlsConn := tls.Client(conn, &tls.Config{
			ServerName:         serverName,
			InsecureSkipVerify: true,
			NextProtos:         []string{"http/1.1"},
		})
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			res.Detail = detailFor(err)
			return finish(res, start)
		}
		setConnDeadline(tlsConn, ctx)

		req := "GET / HTTP/1.1\r\nHost: " + serverName +
			"\r\nUser-Agent: " + probeUserAgent +
			"\r\nAccept: */*\r\nConnection: close\r\n\r\n"
		if _, err := io.WriteString(tlsConn, req); err != nil {
			res.Detail = detailFor(err)
			return finish(res, start)
		}
		if _, err := readHTTPStatus(bufio.NewReader(tlsConn)); err != nil {
			res.Detail = httpFailureDetail(err)
			return finish(res, start)
		}
		res.OK = true
		return finish(res, start)
	}
}

// httpChecker dials addr over plain TCP and accepts any valid HTTP status line
// for GET /.
func httpChecker(id, label, addr, host string) Checker {
	return func(ctx context.Context) contract.ProbeCheckResult {
		res := contract.ProbeCheckResult{ID: id, Class: contract.ProbeClassHTTP, Label: label}
		start := time.Now()
		var dialer net.Dialer
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			res.Detail = detailFor(err)
			return finish(res, start)
		}
		defer conn.Close()
		setConnDeadline(conn, ctx)

		req := "GET / HTTP/1.1\r\nHost: " + host +
			"\r\nUser-Agent: " + probeUserAgent +
			"\r\nAccept: */*\r\nConnection: close\r\n\r\n"
		if _, err := io.WriteString(conn, req); err != nil {
			res.Detail = detailFor(err)
			return finish(res, start)
		}
		if _, err := readHTTPStatus(bufio.NewReader(conn)); err != nil {
			res.Detail = httpFailureDetail(err)
			return finish(res, start)
		}
		res.OK = true
		return finish(res, start)
	}
}

// quicChecker performs a QUIC handshake (ALPN h3) to addr; success means the
// handshake completed.
func quicChecker(id, label, addr, serverName string) Checker {
	return func(ctx context.Context) contract.ProbeCheckResult {
		res := contract.ProbeCheckResult{ID: id, Class: contract.ProbeClassQUIC, Label: label}
		start := time.Now()
		handshakeTimeout := defaultTimeout
		if dl, ok := ctx.Deadline(); ok {
			if left := time.Until(dl); left > 0 {
				handshakeTimeout = left
			}
		}
		tlsConf := &tls.Config{
			ServerName:         serverName,
			NextProtos:         []string{"h3"},
			InsecureSkipVerify: true,
		}
		conn, err := quic.DialAddr(ctx, addr, tlsConf, &quic.Config{
			HandshakeIdleTimeout: handshakeTimeout,
		})
		if err != nil {
			res.Detail = detailFor(err)
			return finish(res, start)
		}
		_ = conn.CloseWithError(0, "")
		res.OK = true
		return finish(res, start)
	}
}

func buildSTUNRequest(txID [12]byte) []byte {
	msg := make([]byte, stunHeaderSize)
	binary.BigEndian.PutUint16(msg[0:2], stunBindingRequest)
	binary.BigEndian.PutUint16(msg[2:4], 0)
	binary.BigEndian.PutUint32(msg[4:8], stunMagicCookie)
	copy(msg[8:20], txID[:])
	return msg
}

func isSTUNBindingSuccess(msg []byte, txID [12]byte) bool {
	if len(msg) < stunHeaderSize {
		return false
	}
	if binary.BigEndian.Uint16(msg[0:2]) != stunBindingResponse {
		return false
	}
	if binary.BigEndian.Uint32(msg[4:8]) != stunMagicCookie {
		return false
	}
	length := int(binary.BigEndian.Uint16(msg[2:4]))
	if stunHeaderSize+length > len(msg) {
		return false
	}
	for i := 0; i < len(txID); i++ {
		if msg[8+i] != txID[i] {
			return false
		}
	}
	return true
}

// stunAttemptTimeout and stunMaxAddresses bound how long one resolved
// address gets and how many addresses one check tries. Variables so tests can
// shrink the budget.
var (
	stunAttemptTimeout = 1200 * time.Millisecond
	stunMaxAddresses   = 4
)

// resolveSTUNHost resolves the STUN target host to IPs (IPv4 first). A
// variable so tests can exercise the fallback without real DNS.
var resolveSTUNHost = defaultSTUNHostIPs

// stunChecker sends a STUN Binding Request over UDP and verifies the Binding
// Success response (0x0101) echoes the magic cookie and transaction ID.
//
// A plain UDP dial only uses the first address of a dual-stack name, so on a
// host with a broken IPv6 path the request vanishes and every strategy fails
// this check. The target is therefore resolved once and each address is tried
// in turn, IPv4 before IPv6.
func stunChecker(id, label, addr string) Checker {
	return func(ctx context.Context) contract.ProbeCheckResult {
		res := contract.ProbeCheckResult{ID: id, Class: contract.ProbeClassSTUN, Label: label}
		start := time.Now()
		var txID [12]byte
		if _, err := rand.Read(txID[:]); err != nil {
			res.Detail = "ошибка запроса"
			return finish(res, start)
		}
		ok, detail := exchangeSTUN(ctx, addr, txID)
		res.OK = ok
		if !ok {
			res.Detail = detail
		}
		return finish(res, start)
	}
}

// exchangeSTUN sends one STUN Binding Request per resolved address until one
// answers. A malformed reply is final; network errors and timeouts move on to
// the next address while the check has time left.
func exchangeSTUN(ctx context.Context, addr string, txID [12]byte) (bool, string) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return false, detailFor(err)
	}
	ips, err := resolveSTUNHost(ctx, host)
	if err != nil {
		return false, detailFor(err)
	}
	if len(ips) == 0 {
		return false, "DNS не отвечает"
	}
	if len(ips) > stunMaxAddresses {
		ips = ips[:stunMaxAddresses]
	}
	last := ""
	for i, ip := range ips {
		if ctx.Err() != nil {
			break
		}
		budget := stunAttemptTimeout
		if remaining := len(ips) - i; remaining > 1 {
			if dl, ok := ctx.Deadline(); ok {
				if left := time.Until(dl) / time.Duration(remaining); left < budget {
					budget = left
				}
			}
		}
		if budget <= 0 {
			budget = time.Millisecond
		}
		ok, detail, final := trySTUNAddress(ctx, net.JoinHostPort(ip.String(), port), txID, budget)
		if ok {
			return true, ""
		}
		if final {
			return false, detail
		}
		last = detail
	}
	if last == "" {
		last = detailFor(ctx.Err())
		if last == "" {
			last = "таймаут"
		}
	}
	return false, last
}

// stunPacketConn is the part of net.Conn the STUN exchange uses; tests inject
// a fake to simulate asynchronous ICMP errors.
type stunPacketConn interface {
	Write(p []byte) (int, error)
	Read(p []byte) (int, error)
}

// stunReadRetryDelay throttles retries after the socket reported an
// asynchronous ICMP error, so a stuck socket cannot spin.
const stunReadRetryDelay = 5 * time.Millisecond

// trySTUNAddress sends a Binding Request to one resolved UDP address. final
// is true when the peer answered with something that is not a valid STUN
// Binding Success, so other addresses cannot help.
func trySTUNAddress(ctx context.Context, address string, txID [12]byte, budget time.Duration) (ok bool, detail string, final bool) {
	attemptCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	var dialer net.Dialer
	conn, err := dialer.DialContext(attemptCtx, "udp", address)
	if err != nil {
		return false, detailFor(err), false
	}
	defer conn.Close()
	setConnDeadline(conn, attemptCtx)
	return exchangeSTUNOnConn(attemptCtx, conn, txID)
}

// exchangeSTUNOnConn writes the Binding Request and waits for the Binding
// Success. A connected UDP socket on Linux reports asynchronous ICMP errors
// with the read: the engine's postrouting workaround for the dropped original
// sends a TTL=1 packet, so the router answers it with ICMP time exceeded and
// the next read returns "no route to host" even though the desynced copy
// reached the server and its real reply arrives right after. Such errors are
// not final: keep reading until the attempt budget runs out. A refused port or
// a timeout stays final for this address.
func exchangeSTUNOnConn(ctx context.Context, conn stunPacketConn, txID [12]byte) (ok bool, detail string, final bool) {
	if _, err := conn.Write(buildSTUNRequest(txID)); err != nil {
		return false, detailFor(err), false
	}
	buf := make([]byte, 512)
	for {
		n, err := conn.Read(buf)
		if err == nil {
			if !isSTUNBindingSuccess(buf[:n], txID) {
				return false, "некорректный ответ STUN", true
			}
			return true, "", false
		}
		detail = detailFor(err)
		if detail != "нет соединения" && detail != "сеть недоступна" && detail != "нет маршрута" {
			return false, detail, false
		}
		timer := time.NewTimer(stunReadRetryDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return false, detailFor(ctx.Err()), false
		case <-timer.C:
		}
	}
}

// defaultSTUNHostIPs resolves host for the STUN check: IP literals pass
// through, names go through the system resolver. IPv4 comes before IPv6 and
// duplicates are dropped.
func defaultSTUNHostIPs(ctx context.Context, host string) ([]net.IP, error) {
	if addr, parseErr := netip.ParseAddr(host); parseErr == nil {
		return []net.IP{net.IP(addr.Unmap().AsSlice())}, nil
	}
	addrs, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	return orderSTUNAddrs(addrs), nil
}

// orderSTUNAddrs maps resolved addresses to IPs with IPv4 first (unmapped,
// deduplicated) so a broken IPv6 path cannot shadow a working IPv4 one.
func orderSTUNAddrs(addrs []netip.Addr) []net.IP {
	v4 := make([]net.IP, 0, len(addrs))
	v6 := make([]net.IP, 0, len(addrs))
	seen := make(map[netip.Addr]struct{}, len(addrs))
	for _, a := range addrs {
		a = a.Unmap()
		if _, dup := seen[a]; dup {
			continue
		}
		seen[a] = struct{}{}
		ip := net.IP(a.AsSlice())
		if a.Is4() {
			v4 = append(v4, ip)
		} else {
			v6 = append(v6, ip)
		}
	}
	return append(v4, v6...)
}
