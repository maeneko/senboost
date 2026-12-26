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

// stunChecker sends a STUN Binding Request over UDP and verifies the Binding
// Success response (0x0101) echoes the magic cookie and transaction ID.
func stunChecker(id, label, addr string) Checker {
	return func(ctx context.Context) contract.ProbeCheckResult {
		res := contract.ProbeCheckResult{ID: id, Class: contract.ProbeClassSTUN, Label: label}
		start := time.Now()
		var txID [12]byte
		if _, err := rand.Read(txID[:]); err != nil {
			res.Detail = "ошибка запроса"
			return finish(res, start)
		}
		var dialer net.Dialer
		conn, err := dialer.DialContext(ctx, "udp", addr)
		if err != nil {
			res.Detail = detailFor(err)
			return finish(res, start)
		}
		defer conn.Close()
		setConnDeadline(conn, ctx)

		if _, err := conn.Write(buildSTUNRequest(txID)); err != nil {
			res.Detail = detailFor(err)
			return finish(res, start)
		}
		buf := make([]byte, 512)
		n, err := conn.Read(buf)
		if err != nil {
			res.Detail = detailFor(err)
			return finish(res, start)
		}
		if !isSTUNBindingSuccess(buf[:n], txID) {
			res.Detail = "некорректный ответ STUN"
			return finish(res, start)
		}
		res.OK = true
		return finish(res, start)
	}
}
