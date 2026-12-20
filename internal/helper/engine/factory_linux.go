//go:build linux

package engine

// newPlatform returns the zapret-rust backed engine on Linux.
func newPlatform(cfg Config) Engine {
	return NewZapretRust(cfg)
}
