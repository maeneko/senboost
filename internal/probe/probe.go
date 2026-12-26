// Package probe runs the real-network connectivity checks of the auto-strategy
// probe: TLS to YouTube, Discord and Cloudflare, HTTP to Discord, QUIC to
// YouTube and a STUN binding to the Discord Voice port range. Every check uses
// system networking (no proxy) and returns a short Russian failure detail.
package probe

import (
	"context"
	"sync"
	"time"

	"github.com/maeneko/senboost/internal/contract"
)

// Fixed check identifiers, classes and labels. The UI renders them as is.
const (
	IDTLSYoutube    = "tls-youtube"
	IDTLSDiscord    = "tls-discord"
	IDTLSCloudflare = "tls-cloudflare"
	IDHTTPDiscord   = "http-discord"
	IDQUICYoutube   = "quic-youtube"
	IDSTUN          = "stun"

	LabelTLSYoutube    = "TLS · YouTube"
	LabelTLSDiscord    = "TLS · Discord"
	LabelTLSCloudflare = "TLS · Cloudflare"
	LabelHTTPDiscord   = "HTTP · Discord"
	LabelQUICYoutube   = "QUIC · YouTube"
	LabelSTUN          = "STUN · Discord Voice"

	defaultTimeout = 4 * time.Second
)

// Targets are the endpoints of the probe suite, kept in one place so they can
// be swapped later.
type Targets struct {
	TLSYoutubeAddr    string
	TLSYoutubeName    string
	TLSDiscordAddr    string
	TLSDiscordName    string
	TLSCloudflareAddr string
	TLSCloudflareName string
	HTTPDiscordAddr   string
	HTTPDiscordHost   string
	QUICYoutubeAddr   string
	QUICYoutubeName   string
	STUNAddr          string
}

// DefaultTargets returns the production endpoints. HTTP targets discord.com:80
// because youtube.com is only matched on tcp 443 by its list profile, and the
// STUN check is a STUN-path sanity probe on the Discord Voice port range (no
// fixed Discord voice STUN endpoint is available).
func DefaultTargets() Targets {
	return Targets{
		TLSYoutubeAddr:    "www.youtube.com:443",
		TLSYoutubeName:    "www.youtube.com",
		TLSDiscordAddr:    "discord.com:443",
		TLSDiscordName:    "discord.com",
		TLSCloudflareAddr: "cloudflare-dns.com:443",
		TLSCloudflareName: "cloudflare-dns.com",
		HTTPDiscordAddr:   "discord.com:80",
		HTTPDiscordHost:   "discord.com",
		QUICYoutubeAddr:   "www.youtube.com:443",
		QUICYoutubeName:   "www.youtube.com",
		STUNAddr:          "stun.l.google.com:19302",
	}
}

// Config configures the probe suite. Empty fields fall back to the defaults.
type Config struct {
	Targets Targets
	// Timeout bounds each check; zero uses 4 seconds.
	Timeout time.Duration
}

// DefaultConfig returns the production configuration.
func DefaultConfig() Config {
	return Config{Targets: DefaultTargets(), Timeout: defaultTimeout}
}

func (c Config) withDefaults() Config {
	def := DefaultTargets()
	t := c.Targets
	if t.TLSYoutubeAddr == "" {
		t.TLSYoutubeAddr = def.TLSYoutubeAddr
	}
	if t.TLSYoutubeName == "" {
		t.TLSYoutubeName = def.TLSYoutubeName
	}
	if t.TLSDiscordAddr == "" {
		t.TLSDiscordAddr = def.TLSDiscordAddr
	}
	if t.TLSDiscordName == "" {
		t.TLSDiscordName = def.TLSDiscordName
	}
	if t.TLSCloudflareAddr == "" {
		t.TLSCloudflareAddr = def.TLSCloudflareAddr
	}
	if t.TLSCloudflareName == "" {
		t.TLSCloudflareName = def.TLSCloudflareName
	}
	if t.HTTPDiscordAddr == "" {
		t.HTTPDiscordAddr = def.HTTPDiscordAddr
	}
	if t.HTTPDiscordHost == "" {
		t.HTTPDiscordHost = def.HTTPDiscordHost
	}
	if t.QUICYoutubeAddr == "" {
		t.QUICYoutubeAddr = def.QUICYoutubeAddr
	}
	if t.QUICYoutubeName == "" {
		t.QUICYoutubeName = def.QUICYoutubeName
	}
	if t.STUNAddr == "" {
		t.STUNAddr = def.STUNAddr
	}
	c.Targets = t
	if c.Timeout <= 0 {
		c.Timeout = defaultTimeout
	}
	return c
}

// Spec is one check of the suite.
type Spec struct {
	ID    string
	Class contract.ProbeClass
	Label string
	Run   Checker
}

// Checker executes one connectivity check. It must honour ctx cancellation.
type Checker func(ctx context.Context) contract.ProbeCheckResult

// Suite is the ordered list of checks run for each strategy.
type Suite struct {
	specs   []Spec
	timeout time.Duration
}

// NewSuite builds a suite from explicit specs; timeout bounds each check.
func NewSuite(specs []Spec, timeout time.Duration) *Suite {
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	return &Suite{specs: specs, timeout: timeout}
}

// DefaultSuite builds the six production network checks.
func DefaultSuite(cfg Config) *Suite {
	cfg = cfg.withDefaults()
	t := cfg.Targets
	specs := []Spec{
		{
			ID:    IDTLSYoutube,
			Class: contract.ProbeClassTLS,
			Label: LabelTLSYoutube,
			Run:   tlsChecker(IDTLSYoutube, LabelTLSYoutube, t.TLSYoutubeAddr, t.TLSYoutubeName),
		},
		{
			ID:    IDTLSDiscord,
			Class: contract.ProbeClassTLS,
			Label: LabelTLSDiscord,
			Run:   tlsChecker(IDTLSDiscord, LabelTLSDiscord, t.TLSDiscordAddr, t.TLSDiscordName),
		},
		{
			ID:    IDTLSCloudflare,
			Class: contract.ProbeClassTLS,
			Label: LabelTLSCloudflare,
			Run:   tlsChecker(IDTLSCloudflare, LabelTLSCloudflare, t.TLSCloudflareAddr, t.TLSCloudflareName),
		},
		{
			ID:    IDHTTPDiscord,
			Class: contract.ProbeClassHTTP,
			Label: LabelHTTPDiscord,
			Run:   httpChecker(IDHTTPDiscord, LabelHTTPDiscord, t.HTTPDiscordAddr, t.HTTPDiscordHost),
		},
		{
			ID:    IDQUICYoutube,
			Class: contract.ProbeClassQUIC,
			Label: LabelQUICYoutube,
			Run:   quicChecker(IDQUICYoutube, LabelQUICYoutube, t.QUICYoutubeAddr, t.QUICYoutubeName),
		},
		{
			ID:    IDSTUN,
			Class: contract.ProbeClassSTUN,
			Label: LabelSTUN,
			Run:   stunChecker(IDSTUN, LabelSTUN, t.STUNAddr),
		},
	}
	return NewSuite(specs, cfg.Timeout)
}

// Count returns the number of checks in the suite.
func (s *Suite) Count() int { return len(s.specs) }

// Run executes every check concurrently and returns results in suite order.
// Each check gets its own timeout context derived from ctx.
func (s *Suite) Run(ctx context.Context) []contract.ProbeCheckResult {
	return s.RunWithProgress(ctx, nil)
}

// RunWithProgress is Run with an optional progress callback. onProgress is
// called once per finished check with the number of checks finished so far
// (1..total, strictly increasing) and the suite total. Callbacks may arrive
// from different check goroutines but never overlap.
func (s *Suite) RunWithProgress(ctx context.Context, onProgress func(completed, total int)) []contract.ProbeCheckResult {
	results := make([]contract.ProbeCheckResult, len(s.specs))
	total := len(s.specs)
	var progressMu sync.Mutex
	finished := 0
	var wg sync.WaitGroup
	for i, spec := range s.specs {
		wg.Add(1)
		go func(i int, spec Spec) {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, s.timeout)
			defer cancel()
			res := spec.Run(cctx)
			res.ID = spec.ID
			res.Class = spec.Class
			res.Label = spec.Label
			results[i] = res
			if onProgress != nil {
				progressMu.Lock()
				finished++
				onProgress(finished, total)
				progressMu.Unlock()
			}
		}(i, spec)
	}
	wg.Wait()
	return results
}
