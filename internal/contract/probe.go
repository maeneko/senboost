package contract

import "time"

// ProbeStatus is the lifecycle state of an auto-strategy probe run.
type ProbeStatus string

const (
	ProbeIdle      ProbeStatus = "idle"
	ProbeRunning   ProbeStatus = "running"
	ProbeDone      ProbeStatus = "done"
	ProbeCancelled ProbeStatus = "cancelled"
	ProbeError     ProbeStatus = "error"
)

// ProbeClass groups connectivity checks by protocol.
type ProbeClass string

const (
	ProbeClassTLS  ProbeClass = "tls"
	ProbeClassHTTP ProbeClass = "http"
	ProbeClassQUIC ProbeClass = "quic"
	ProbeClassSTUN ProbeClass = "stun"
)

// ProbeCheckResult is the outcome of one connectivity check.
type ProbeCheckResult struct {
	ID        string     `json:"id"`
	Class     ProbeClass `json:"class"`
	Label     string     `json:"label"`
	OK        bool       `json:"ok"`
	Skipped   bool       `json:"skipped,omitempty"`
	LatencyMs int64      `json:"latencyMs,omitempty"`
	Detail    string     `json:"detail,omitempty"`
}

// ProbeStrategyResult is the outcome of probing one strategy.
type ProbeStrategyResult struct {
	StrategyID string             `json:"strategyId"`
	Name       string             `json:"name"`
	Started    bool               `json:"started"`
	Score      int                `json:"score"`
	Total      int                `json:"total"`
	Checks     []ProbeCheckResult `json:"checks"`
	Error      string             `json:"error,omitempty"`
}

// ProbeState is the complete auto-strategy probe snapshot. It is also the
// payload of the probe:state event.
type ProbeState struct {
	Status      ProbeStatus `json:"status"`
	StartedAt   *time.Time  `json:"startedAt,omitempty"`
	FinishedAt  *time.Time  `json:"finishedAt,omitempty"`
	Current     string      `json:"current,omitempty"`
	CurrentName string      `json:"currentName,omitempty"`
	Completed   int         `json:"completed"`
	Total       int         `json:"total"`
	// CheckCompleted and CheckTotal track the currently probed strategy's
	// checks: 0..CheckTotal while running, both zero outside a run.
	CheckCompleted int                   `json:"checkCompleted"`
	CheckTotal     int                   `json:"checkTotal"`
	Results        []ProbeStrategyResult `json:"results"`
	BestStrategyID string                `json:"bestStrategyId,omitempty"`
	BestName       string                `json:"bestName,omitempty"`
	Applied        bool                  `json:"applied,omitempty"`
	WasRunning     bool                  `json:"wasRunning,omitempty"`
	Message        string                `json:"message,omitempty"`
	Error          string                `json:"error,omitempty"`
}
