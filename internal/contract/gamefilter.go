package contract

import (
	"strconv"
	"strings"
	"unicode/utf8"
)

// GameFilterMode selects which protocols Flowseal's Game Filter captures.
type GameFilterMode string

const (
	GameFilterOff    GameFilterMode = "off"
	GameFilterTCPUDP GameFilterMode = "tcp-udp"
	GameFilterTCP    GameFilterMode = "tcp"
	GameFilterUDP    GameFilterMode = "udp"
)

// DefaultGameFilterPorts is the high-port range the Game Filter captures when
// it is enabled without a custom range.
const DefaultGameFilterPorts = "1024-65535"

const (
	gameFilterRangeMaxLen    = 256
	gameFilterRangeMaxTokens = 64
	gameFilterPortMin        = 1
	gameFilterPortMax        = 65535
)

// GameFilterSettings is the full Game Filter configuration: the mode plus the
// TCP and UDP port lists. Both ranges are always kept, even when the mode
// ignores one, because the settings UI lets users edit them independently.
type GameFilterSettings struct {
	Mode     GameFilterMode `json:"mode"`
	TCPRange string         `json:"tcpRange"`
	UDPRange string         `json:"udpRange"`
}

// DefaultGameFilterSettings returns the off state with both default ranges.
func DefaultGameFilterSettings() GameFilterSettings {
	return GameFilterSettings{
		Mode:     GameFilterOff,
		TCPRange: DefaultGameFilterPorts,
		UDPRange: DefaultGameFilterPorts,
	}
}

// Valid reports whether m is one of the four supported Game Filter modes.
func (m GameFilterMode) Valid() bool {
	switch m {
	case GameFilterOff, GameFilterTCPUDP, GameFilterTCP, GameFilterUDP:
		return true
	}
	return false
}

// WithDefaults fills empty mode and range fields with the defaults (off and
// 1024-65535). Non-empty values are left as-is and must still be validated.
func (s GameFilterSettings) WithDefaults() GameFilterSettings {
	if s.Mode == "" {
		s.Mode = GameFilterOff
	}
	if strings.TrimSpace(s.TCPRange) == "" {
		s.TCPRange = DefaultGameFilterPorts
	}
	if strings.TrimSpace(s.UDPRange) == "" {
		s.UDPRange = DefaultGameFilterPorts
	}
	return s
}

// Validate checks the mode and both port ranges and returns the normalized
// settings (trimmed range tokens joined with commas). Both ranges are always
// validated regardless of the mode. Errors are CodeBadRequest with Russian
// messages suitable for showing in the UI.
func (s GameFilterSettings) Validate() (GameFilterSettings, error) {
	if !s.Mode.Valid() {
		return GameFilterSettings{}, NewError(CodeBadRequest, "неизвестный режим Game Filter")
	}
	tcp, err := NormalizeGameFilterRange("TCP", s.TCPRange)
	if err != nil {
		return GameFilterSettings{}, err
	}
	udp, err := NormalizeGameFilterRange("UDP", s.UDPRange)
	if err != nil {
		return GameFilterSettings{}, err
	}
	return GameFilterSettings{Mode: s.Mode, TCPRange: tcp, UDPRange: udp}, nil
}

// NormalizeGameFilterRange validates one protocol's port list and returns the
// normalized comma-separated value. kind ("TCP" or "UDP") appears in the error
// message. The list accepts ports (N) and inclusive ranges (N-M), decimal
// digits only, each port in 1..65535 with range start <= end.
func NormalizeGameFilterRange(kind, raw string) (string, error) {
	invalid := func() error {
		return NewError(CodeBadRequest,
			"некорректный диапазон портов %s: укажите порты или диапазоны 1–65535, например %s",
			kind, DefaultGameFilterPorts)
	}

	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", invalid()
	}
	if utf8.RuneCountInString(trimmed) > gameFilterRangeMaxLen {
		return "", NewError(CodeBadRequest,
			"диапазон портов %s слишком длинный: максимум %d символов",
			kind, gameFilterRangeMaxLen)
	}

	tokens := strings.Split(trimmed, ",")
	if len(tokens) > gameFilterRangeMaxTokens {
		return "", NewError(CodeBadRequest,
			"диапазон портов %s: слишком много значений (максимум %d)",
			kind, gameFilterRangeMaxTokens)
	}

	out := make([]string, 0, len(tokens))
	for _, token := range tokens {
		token = strings.TrimSpace(token)
		if token == "" {
			return "", invalid()
		}
		if err := validateRangeToken(token); err != nil {
			return "", invalid()
		}
		out = append(out, token)
	}
	return strings.Join(out, ","), nil
}

func validateRangeToken(token string) error {
	parts := strings.Split(token, "-")
	if len(parts) > 2 {
		return NewError(CodeBadRequest, "bad range")
	}
	lo, err := parsePort(parts[0])
	if err != nil {
		return err
	}
	if len(parts) == 2 {
		hi, err := parsePort(parts[1])
		if err != nil {
			return err
		}
		if lo > hi {
			return NewError(CodeBadRequest, "reversed range")
		}
	}
	return nil
}

func parsePort(s string) (int, error) {
	if s == "" {
		return 0, NewError(CodeBadRequest, "empty port")
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return 0, NewError(CodeBadRequest, "not a decimal port")
		}
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, err
	}
	if n < gameFilterPortMin || n > gameFilterPortMax {
		return 0, NewError(CodeBadRequest, "port out of range")
	}
	return n, nil
}
