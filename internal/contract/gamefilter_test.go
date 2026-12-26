package contract

import (
	"strings"
	"testing"
)

func TestGameFilterValidateModes(t *testing.T) {
	for _, mode := range []GameFilterMode{GameFilterOff, GameFilterTCPUDP, GameFilterTCP, GameFilterUDP} {
		settings := GameFilterSettings{Mode: mode, TCPRange: "1024-65535", UDPRange: "1024-65535"}
		got, err := settings.Validate()
		if err != nil {
			t.Fatalf("mode %q rejected: %v", mode, err)
		}
		if got != settings {
			t.Fatalf("mode %q normalized to %+v, want %+v", mode, got, settings)
		}
	}

	for _, mode := range []GameFilterMode{"", "both", "TCP", "udp-only"} {
		_, err := (GameFilterSettings{Mode: mode, TCPRange: "1024-65535", UDPRange: "1024-65535"}).Validate()
		if err == nil {
			t.Fatalf("mode %q accepted", mode)
		}
		if ErrorCodeOf(err) != CodeBadRequest {
			t.Fatalf("mode %q code = %s, want BAD_REQUEST", mode, ErrorCodeOf(err))
		}
		if pe, ok := err.(*Error); !ok || pe.Message != "неизвестный режим Game Filter" {
			t.Fatalf("mode %q err = %v", mode, err)
		}
	}
}

func TestGameFilterValidateRanges(t *testing.T) {
	valid := []struct {
		name string
		tcp  string
		udp  string
		want string // normalized TCP
	}{
		{"single port", "443", "53", "443"},
		{"range", "1024-65535", "1-65535", "1024-65535"},
		{"boundary lower", "1", "1-1", "1"},
		{"boundary upper", "65535", "65535-65535", "65535"},
		{"list of ports and ranges", "80,443,1024-65535", "53,50000-50100", "80,443,1024-65535"},
		{"spaces around tokens", "  80 , 443 ,1024-65535  ", " 53 ", "80,443,1024-65535"},
		{"outer whitespace", "\t1024-65535\n", " 1024-65535 ", "1024-65535"},
		{"adjacent range", "65534-65535", "1024-1024", "65534-65535"},
	}
	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			got, err := (GameFilterSettings{Mode: GameFilterTCPUDP, TCPRange: tt.tcp, UDPRange: tt.udp}).Validate()
			if err != nil {
				t.Fatalf("Validate(%q, %q) error: %v", tt.tcp, tt.udp, err)
			}
			if got.TCPRange != tt.want {
				t.Fatalf("TCPRange = %q, want %q", got.TCPRange, tt.want)
			}
		})
	}

	invalid := []struct {
		name string
		tcp  string
		udp  string
		want string
	}{
		{"empty tcp", "", "1024-65535", "некорректный диапазон портов TCP"},
		{"empty udp", "1024-65535", "   ", "некорректный диапазон портов UDP"},
		{"tcp port zero", "0", "1024-65535", "некорректный диапазон портов TCP"},
		{"tcp port 65536", "65536", "1024-65535", "некорректный диапазон портов TCP"},
		{"udp port zero", "1024-65535", "0", "некорректный диапазон портов UDP"},
		{"udp port 65536", "1024-65535", "70000", "некорректный диапазон портов UDP"},
		{"reversed range", "65535-1024", "1024-65535", "некорректный диапазон портов TCP"},
		{"range ends zero", "0-1024", "1024-65535", "некорректный диапазон портов TCP"},
		{"range ends too high", "1024-65536", "1024-65535", "некорректный диапазон портов TCP"},
		{"letters", "abc", "1024-65535", "некорректный диапазон портов TCP"},
		{"mixed garbage", "443-abc", "1024-65535", "некорректный диапазон портов TCP"},
		{"negative", "-443", "1024-65535", "некорректный диапазон портов TCP"},
		{"plus sign", "+443", "1024-65535", "некорректный диапазон портов TCP"},
		{"double hyphen", "1-2-3", "1024-65535", "некорректный диапазон портов TCP"},
		{"missing end", "1024-", "1024-65535", "некорректный диапазон портов TCP"},
		{"missing start", "-1024", "1024-65535", "некорректный диапазон портов TCP"},
		{"empty token", "80,,443", "1024-65535", "некорректный диапазон портов TCP"},
		{"trailing comma", "80,443,", "1024-65535", "некорректный диапазон портов TCP"},
		{"internal spaces in range", "1024 - 65535", "1024-65535", "некорректный диапазон портов TCP"},
		{"semicolon", "80;443", "1024-65535", "некорректный диапазон портов TCP"},
		{"bad udp token", "1024-65535", "53,foo", "некорректный диапазон портов UDP"},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			settings := GameFilterSettings{Mode: GameFilterTCPUDP, TCPRange: tt.tcp, UDPRange: tt.udp}
			_, err := settings.Validate()
			if err == nil {
				t.Fatalf("Validate(%q, %q) accepted", tt.tcp, tt.udp)
			}
			if ErrorCodeOf(err) != CodeBadRequest {
				t.Fatalf("code = %s, want BAD_REQUEST (%v)", ErrorCodeOf(err), err)
			}
			pe, ok := err.(*Error)
			if !ok {
				t.Fatalf("err = %T %v, want *Error", err, err)
			}
			if !strings.HasPrefix(pe.Message, tt.want) {
				t.Fatalf("message = %q, want prefix %q", pe.Message, tt.want)
			}
		})
	}
}

func TestGameFilterValidatesIgnoredRange(t *testing.T) {
	// TCP mode ignores UDPRange, but the range is still validated.
	settings := GameFilterSettings{Mode: GameFilterTCP, TCPRange: "1024-65535", UDPRange: "bad"}
	if _, err := settings.Validate(); err == nil || ErrorCodeOf(err) != CodeBadRequest {
		t.Fatalf("ignored UDP range accepted: %v", err)
	}
	// Off mode still validates both ranges.
	settings = GameFilterSettings{Mode: GameFilterOff, TCPRange: "", UDPRange: "1024-65535"}
	if _, err := settings.Validate(); err == nil || ErrorCodeOf(err) != CodeBadRequest {
		t.Fatalf("off mode accepted empty TCP range: %v", err)
	}
}

func TestGameFilterRangeLimits(t *testing.T) {
	// 256 chars is allowed; 257 is rejected by the length cap.
	long := strings.Repeat("1,", 127) + "11" // 256 chars, 128 tokens -> token limit
	if len(long) != 256 {
		t.Fatalf("fixture length = %d", len(long))
	}
	_, err := NormalizeGameFilterRange("TCP", long)
	if err == nil || !strings.Contains(err.(*Error).Message, "слишком много") {
		t.Fatalf("128 tokens err = %v", err)
	}

	tokens64 := strings.TrimSuffix(strings.Repeat("1,", 64), ",")
	if got, err := NormalizeGameFilterRange("TCP", tokens64); err != nil || got != tokens64 {
		t.Fatalf("64 tokens = %q, %v", got, err)
	}
	tokens65 := tokens64 + ",2"
	if _, err := NormalizeGameFilterRange("TCP", tokens65); err == nil || !strings.Contains(err.(*Error).Message, "слишком много") {
		t.Fatalf("65 tokens err = %v", err)
	}

	tooLong := strings.Repeat("1", 257)
	if _, err := NormalizeGameFilterRange("UDP", tooLong); err == nil || !strings.Contains(err.(*Error).Message, "слишком длинный") {
		t.Fatalf("257 chars err = %v", err)
	}
}

func TestGameFilterWithDefaults(t *testing.T) {
	got := (GameFilterSettings{}).WithDefaults()
	if got != DefaultGameFilterSettings() {
		t.Fatalf("WithDefaults() = %+v, want %+v", got, DefaultGameFilterSettings())
	}
	custom := GameFilterSettings{Mode: GameFilterTCP, TCPRange: " 80 , 443 ", UDPRange: ""}
	if got := custom.WithDefaults(); got.Mode != GameFilterTCP || got.TCPRange != " 80 , 443 " || got.UDPRange != DefaultGameFilterPorts {
		t.Fatalf("WithDefaults(custom) = %+v", got)
	}
}
