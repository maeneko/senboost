//go:build !windows

package setup

import (
	"strings"
	"testing"
)

func TestSystemdUnitForUser(t *testing.T) {
	unit := systemdUnit("/opt/senboost/bin/senboost-helper", "/home/alice/.local/share/senboost", "alice")
	for _, want := range []string{
		"[Unit]\nDescription=SenBoost privileged helper\nAfter=network.target\nStartLimitIntervalSec=0\nRequiresMountsFor=/home/alice/.local/share/senboost\n",
		"[Service]\nType=simple\nUser=alice\n",
		"Environment=SENBOOST_STATE_DIR=/home/alice/.local/share/senboost\nEnvironment=SENBOOST_HELPER_SERVICE=1\n",
		"AmbientCapabilities=CAP_NET_ADMIN CAP_NET_RAW\n",
		"CapabilityBoundingSet=CAP_NET_ADMIN CAP_NET_RAW\n",
		"ExecStart=/opt/senboost/bin/senboost-helper serve --engine=auto\n",
		"Restart=always\nRestartSec=2\n",
		"[Install]\nWantedBy=multi-user.target\n",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit missing %q:\n%s", want, unit)
		}
	}
}

func TestSystemdUnitForRootAndQuotedPaths(t *testing.T) {
	unit := systemdUnit("/home/a b/bin/senboost-helper", "/home/a b/state", "")
	if strings.Contains(unit, "User=") {
		t.Errorf("root unit must not set User=:\n%s", unit)
	}
	if !strings.Contains(unit, `ExecStart="/home/a b/bin/senboost-helper" serve --engine=auto`) {
		t.Errorf("helper path with spaces not quoted:\n%s", unit)
	}
	if !strings.Contains(unit, `Environment="SENBOOST_STATE_DIR=/home/a b/state"`) {
		t.Errorf("state dir with spaces not quoted:\n%s", unit)
	}
	if !strings.Contains(unit, `RequiresMountsFor="/home/a b/state"`) {
		t.Errorf("state dir with spaces not quoted in RequiresMountsFor:\n%s", unit)
	}
}

func TestSystemdQuote(t *testing.T) {
	cases := map[string]string{
		"":              `""`,
		"/plain/path":   "/plain/path",
		"/with space/x": `"/with space/x"`,
		`/with"quote`:   `"/with\"quote"`,
		`/with\slash`:   `"/with\\slash"`,
	}
	for in, want := range cases {
		if got := systemdQuote(in); got != want {
			t.Errorf("systemdQuote(%q) = %q, want %q", in, got, want)
		}
	}
}
