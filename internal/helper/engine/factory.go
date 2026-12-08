package engine

// Config configures the platform engine built by New.
type Config struct {
	// AssetsDir is the zapret2 asset root: it must contain bin/winws2.exe,
	// lists/ and lua/. It is ignored on platforms without a real engine.
	AssetsDir string
	// Observer receives lifecycle notifications. NewDispatch installs itself
	// as the observer later; passing it here too means no startup line is
	// lost between construction and dispatch wiring.
	Observer Observer
}

// New builds the engine for the current platform: winws2 on Windows and the
// deterministic fake engine everywhere else (macOS and Linux are not ported
// yet).
func New(cfg Config) Engine {
	return newPlatform(cfg)
}

// NewFake builds the deterministic fake engine regardless of platform.
func NewFake() Engine {
	return newFake()
}
