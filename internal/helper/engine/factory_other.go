//go:build !windows

package engine

// newPlatform returns the fake engine: macOS and Linux have no ported engine
// yet, and cfg.AssetsDir is ignored there.
func newPlatform(cfg Config) Engine {
	fake := newFake()
	if cfg.Observer != nil {
		fake.SetObserver(cfg.Observer)
	}
	return fake
}
