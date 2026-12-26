package engine

import (
	"errors"

	"github.com/maeneko/senboost/internal/senawg"
)

// ErrSenAWGRunning blocks the engine when SenAWG's VPN tunnel is active:
// two WinDivert/nftables engines would fight over traffic. The SenAWG window
// itself may stay open with the VPN off. The text is shown as-is in the
// engine error notice.
var ErrSenAWGRunning = errors.New("Сначала выключите SenAWG!")

// senAWGTunnelRunning reports whether a SenAWG VPN tunnel is currently active.
func senAWGTunnelRunning() bool {
	return senawg.Running()
}
