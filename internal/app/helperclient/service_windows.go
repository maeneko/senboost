//go:build windows

package helperclient

import (
	"github.com/maeneko/senboost/internal/app/serviceprobe"
	"github.com/maeneko/senboost/internal/contract"
)

// serviceOwnsPipe reports whether the Windows helper service owns (or is about
// to own) the helper pipe, so the console-helper fallback must not be spawned.
// It is true while SenBoostHelper is running/starting/etc. and while it is
// stopped with an automatic start type: at boot (service start-at-boot vs the
// GUI's own auto-start tick) or during a crash recovery restart the SCM is
// starting the service, and a console helper spawned through UAC would race it
// for the pipe — one of them loses and the failed one flaps. While blocked the
// reconnect loop simply retries dialing until the service is listening.
func serviceOwnsPipe() bool {
	return serviceprobe.ShouldBlockSpawn(serviceprobe.Probe(contract.HelperServiceName))
}
