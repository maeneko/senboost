package strategies

import "testing"

func TestGameFilterRanges(t *testing.T) {
	tests := []struct {
		name     string
		mode     string
		tcpRange string
		udpRange string
		wantTCP  string
		wantUDP  string
	}{
		{"off", "off", "1024-65535", "1024-65535", DefaultGameFilter, DefaultGameFilter},
		{"tcp-udp default", "tcp-udp", "", "", DefaultGameFilterPorts, DefaultGameFilterPorts},
		{"tcp-udp custom", "tcp-udp", " 80 , 443 ", "50000-50100", "80 , 443", "50000-50100"},
		{"tcp", "tcp", "80,443", "50000-50100", "80,443", DefaultGameFilter},
		{"udp", "udp", "80,443", "50000-50100", DefaultGameFilter, "50000-50100"},
		{"unknown falls back off", "weird", "80", "53", DefaultGameFilter, DefaultGameFilter},
		{"empty mode off", "", "80", "53", DefaultGameFilter, DefaultGameFilter},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tcp, udp := GameFilterRanges(tt.mode, tt.tcpRange, tt.udpRange)
			if tcp != tt.wantTCP || udp != tt.wantUDP {
				t.Fatalf("GameFilterRanges(%q, %q, %q) = (%q, %q), want (%q, %q)",
					tt.mode, tt.tcpRange, tt.udpRange, tcp, udp, tt.wantTCP, tt.wantUDP)
			}
		})
	}
}
