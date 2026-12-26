package senawg

import "testing"

func TestIsTunnelDaemon(t *testing.T) {
	matches := []string{
		"amneziawg-go",
		"AmneziaWG-Go",
		"/Library/PrivilegedHelperTools/ru.senawg.helper/amneziawg-go",
		"/usr/local/bin/amneziawg-go",
		"/opt/homebrew/bin/amneziawg-go -f utun",
		`"/Library/PrivilegedHelperTools/ru.senawg.helper/amneziawg-go"`,
		"  /usr/local/bin/amneziawg-go  ",
	}
	for _, comm := range matches {
		if !isTunnelDaemon(comm) {
			t.Fatalf("isTunnelDaemon(%q) = false, want true", comm)
		}
	}
	nonMatches := []string{
		"",
		"SenAWG",
		"senawg",
		"/Applications/SenAWG.app/Contents/MacOS/SenAWG",
		`C:\Program Files\SenAWG\SenAWG.exe`,
		"SenAWG Helper.exe",
		"senawg-helper",
		"awg-helper",
		"/Library/PrivilegedHelperTools/ru.senawg.helper/awg-helper",
		"amneziawg-go-helper",
		"my-amneziawg-go",
		"amneziawg",
		"SenBoost.exe",
		"senboost-helper.exe",
		"electron.exe",
		"explorer.exe",
	}
	for _, comm := range nonMatches {
		if isTunnelDaemon(comm) {
			t.Fatalf("isTunnelDaemon(%q) = true, want false", comm)
		}
	}
}

func TestHasTunnelDaemon(t *testing.T) {
	output := "launchd\n/Applications/SenAWG.app/Contents/MacOS/SenAWG\n" +
		"/Library/PrivilegedHelperTools/ru.senawg.helper/awg-helper\n" +
		"/Library/PrivilegedHelperTools/ru.senawg.helper/amneziawg-go\n"
	if !hasTunnelDaemon(output) {
		t.Fatal("hasTunnelDaemon() = false with daemon line present")
	}
	withoutDaemon := "launchd\n/Applications/SenAWG.app/Contents/MacOS/SenAWG\n" +
		"/Library/PrivilegedHelperTools/ru.senawg.helper/awg-helper\n" +
		"/Library/PrivilegedHelperTools/ru.senawg.helper/awg.sh\n"
	if hasTunnelDaemon(withoutDaemon) {
		t.Fatal("hasTunnelDaemon() = true with only SenAWG app/helper processes")
	}
}

func TestTunnelIdentifiers(t *testing.T) {
	if windowsTunnelServiceName != "AmneziaWGTunnel$SenAWG" {
		t.Fatalf("windowsTunnelServiceName = %q", windowsTunnelServiceName)
	}
	if linuxTunnelInterface != "senawg0" {
		t.Fatalf("linuxTunnelInterface = %q", linuxTunnelInterface)
	}
	if tunnelDaemonName != "amneziawg-go" {
		t.Fatalf("tunnelDaemonName = %q", tunnelDaemonName)
	}
}

func TestRunningOverride(t *testing.T) {
	t.Setenv("SENBOOST_SENAWG_RUNNING", "1")
	if !Running() {
		t.Fatal("Running() = false with test override")
	}
	t.Setenv("SENBOOST_SENAWG_RUNNING", "0")
	if Running() {
		t.Fatal("Running() = true with test override off")
	}
}
