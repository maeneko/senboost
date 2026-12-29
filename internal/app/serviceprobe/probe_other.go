//go:build !windows

package serviceprobe

// Probe always reports no service outside Windows: there is no SCM and the
// GUI spawns the helper directly.
func Probe(string) Snapshot { return Snapshot{} }
