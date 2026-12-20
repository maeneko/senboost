package engine

import (
	"errors"

	"github.com/maeneko/senboost/internal/senawg"
)

// ErrSenAWGRunning blocks the engine when another DPI bypass (SenAWG) is
// already running: two WinDivert/nftables engines would fight over traffic.
// The text is shown as-is in the engine error notice.
var ErrSenAWGRunning = errors.New("Сначала выключите SenAWG!")

// senAWGProcessRunning reports whether a SenAWG process is currently alive.
func senAWGProcessRunning() bool {
	return senawg.Running()
}
