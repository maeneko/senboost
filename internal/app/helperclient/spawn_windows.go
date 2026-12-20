//go:build windows

package helperclient

import (
	"context"
	"time"

	"github.com/maeneko/senboost/internal/app/elevate"
)

// The helper owns the privileged engine process (winws2 needs administrator
// rights to load WinDivert), so spawning it on Windows goes through UAC and
// runs hidden. UAC may wait for the user, so give the first dial more room.
const helperSpawnWait = 20 * time.Second

func startHelper(_ context.Context, path string, args []string) error {
	return elevate.Run(path, args)
}
