//go:build windows

package engine

// newPlatform returns the zapret2 engine on Windows.
func newPlatform(cfg Config) Engine {
	return NewWinws2(cfg)
}
