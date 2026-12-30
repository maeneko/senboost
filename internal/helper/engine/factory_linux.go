//go:build linux

package engine

// newPlatform returns the nfqws (bol-van/zapret + nftables) engine on Linux.
func newPlatform(cfg Config) Engine {
	return NewNfqws(cfg)
}
