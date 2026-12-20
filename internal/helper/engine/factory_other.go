//go:build !windows && !linux

package engine

// newPlatform returns the fake engine: macOS has no ported engine yet, and
// cfg.AssetsDir is ignored there.
func newPlatform(cfg Config) Engine {
	fake := newFake()
	if cfg.Observer != nil {
		fake.SetObserver(cfg.Observer)
	}
	return fake
}
