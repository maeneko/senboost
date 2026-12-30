package strategies

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func testOptions(t *testing.T) Options {
	t.Helper()
	root := t.TempDir()
	return Options{
		BinDir:    filepath.Join(root, "bin"),
		ListsDir:  filepath.Join(root, "lists"),
		LuaDir:    filepath.Join(root, "lua"),
		YoutubeWS: true,
	}
}

func withSep(dir string) string {
	if strings.HasSuffix(dir, string(os.PathSeparator)) {
		return dir
	}
	return dir + string(os.PathSeparator)
}

func TestCatalog(t *testing.T) {
	all := WindowsAll()
	if len(all) != 24 {
		t.Fatalf("catalog size = %d, want 24", len(all))
	}

	seen := make(map[string]bool, len(all))
	for _, s := range all {
		if s.ID == "" || s.Name == "" {
			t.Fatalf("strategy with empty id/name: %+v", s)
		}
		if seen[s.ID] {
			t.Fatalf("duplicate strategy id %q", s.ID)
		}
		seen[s.ID] = true
		if len(s.Args) == 0 {
			t.Fatalf("strategy %q has no args", s.ID)
		}
		if got, ok := WindowsGet(s.ID); !ok || got.Name != s.Name {
			t.Fatalf("Get(%q) = %+v, %v", s.ID, got, ok)
		}
	}

	if got := len(WindowsIDs()); got != len(all) {
		t.Fatalf("IDs() len = %d", got)
	}
	if _, ok := WindowsGet("does-not-exist"); ok {
		t.Fatal("Get returned an unknown strategy")
	}

	// WindowsAll() must hand out copies.
	first := WindowsAll()
	first[0].Args[0] = "mutated"
	if WindowsAll()[0].Args[0] == "mutated" {
		t.Fatal("WindowsAll() leaks the embedded catalog")
	}
}

func TestExpandLeavesNoPlaceholders(t *testing.T) {
	opts := testOptions(t)
	for _, s := range WindowsAll() {
		args, err := Expand(s, opts)
		if err != nil {
			t.Fatalf("%s: %v", s.ID, err)
		}
		if len(args) == 0 {
			t.Fatalf("%s: empty expansion", s.ID)
		}
		for _, arg := range args {
			if strings.Contains(arg, "%") {
				t.Fatalf("%s: unresolved placeholder in %q", s.ID, arg)
			}
		}
	}
}

func TestExpandALTGolden(t *testing.T) {
	opts := testOptions(t)
	s, ok := WindowsGet("alt")
	if !ok {
		t.Fatal("alt is missing")
	}
	args, err := Expand(s, opts)
	if err != nil {
		t.Fatal(err)
	}

	lua := withSep(opts.LuaDir)
	lists := withSep(opts.ListsDir)
	want := []string{
		"--wf-tcp-out=80,443,2053,2083,2087,2096,8443,12",
		"--wf-udp-out=443,19294-19344,50000-50100,12",
		"--wf-tcp-empty=1",
		"--ipcache-hostname=1",
		`--lua-init=@` + lua + `wssize-compensate.lua`,
		`--lua-init=@` + lua + `wssize-retry.lua`,
		`--lua-init=@` + lua + `blobs.lua`,
		`--lua-init=@` + lua + `zapret-lib.lua`,
		`--lua-init=@` + lua + `zapret-antidpi.lua`,
		"--template=i",
		`--ipset-exclude=` + lists + `ipset-exclude.txt`,
		`--ipset-exclude=` + lists + `ipset-exclude-user.txt`,
		"--new",
		"--template=h",
		`--hostlist-exclude=` + lists + `list-exclude.txt`,
		`--hostlist-exclude=` + lists + `list-exclude-user.txt`,
		"--import=i",
		"--new",
		"--name=GooglevideoWS",
	}
	if len(args) < len(want) {
		t.Fatalf("alt expanded to %d args, want at least %d", len(args), len(want))
	}
	if !reflect.DeepEqual(args[:len(want)], want) {
		t.Fatalf("alt prefix mismatch:\n got: %v\nwant: %v", args[:len(want)], want)
	}

	// The WS block must sit before the first named profile.
	var wsAt, firstNameAt = -1, -1
	for i, arg := range args {
		if arg == "--name=GooglevideoWS" && wsAt == -1 {
			wsAt = i
		}
		if arg == "--name=Domain Quic" && firstNameAt == -1 {
			firstNameAt = i
		}
	}
	if wsAt == -1 || firstNameAt == -1 || wsAt >= firstNameAt {
		t.Fatalf("GooglevideoWS block at %d, first profile name at %d", wsAt, firstNameAt)
	}

	// The profile ends with --new immediately before the first named profile.
	if args[firstNameAt-1] != "--new" || args[firstNameAt] != `--name=Domain Quic` {
		t.Fatalf("unexpected profile boundary: %v", args[firstNameAt-1:firstNameAt+1])
	}
}

func TestExpandGeneralGolden(t *testing.T) {
	opts := testOptions(t)
	opts.GameFilterTCP = "1024-65535"
	opts.GameFilterUDP = "1024-65535"

	s, ok := WindowsGet("general")
	if !ok {
		t.Fatal("general is missing")
	}
	args, err := Expand(s, opts)
	if err != nil {
		t.Fatal(err)
	}

	if got, want := args[0], "--wf-tcp-out=80,443,2053,2083,2087,2096,8443,1024-65535"; got != want {
		t.Fatalf("args[0] = %q, want %q", got, want)
	}
	if got, want := args[1], "--wf-udp-out=443,19294-19344,50000-50100,1024-65535"; got != want {
		t.Fatalf("args[1] = %q, want %q", got, want)
	}
	if got, want := args[2], "--wf-tcp-empty=1"; got != want {
		t.Fatalf("args[2] = %q, want %q", got, want)
	}
	if got, want := args[len(args)-2], "--payload=all"; got != want {
		t.Fatalf("penultimate arg = %q, want %q", got, want)
	}
	if got, want := args[len(args)-1], "--lua-desync=fake:blob=ACTIVE_GAME:repeats=12:payload=all"; got != want {
		t.Fatalf("last arg = %q, want %q", got, want)
	}
	if !contains(args, "--lua-desync=multidisorder:pos=1,midsld-1:ip_id=zero") {
		t.Fatal("general is missing the default ws-disorder profile")
	}
}

func TestExpandWithoutYoutubeWS(t *testing.T) {
	opts := testOptions(t)
	opts.YoutubeWS = false
	for _, id := range []string{"alt", "general"} {
		s, _ := WindowsGet(id)
		args, err := Expand(s, opts)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		for _, arg := range args {
			if strings.Contains(arg, "GooglevideoWS") || strings.Contains(arg, "wssize") || strings.Contains(arg, "--wf-tcp-empty=1") || strings.Contains(arg, "--ipcache-hostname=1") {
				t.Fatalf("%s: WS arg survived: %q", id, arg)
			}
			if strings.Contains(arg, "%") {
				t.Fatalf("%s: unresolved placeholder %q", id, arg)
			}
		}
		if !contains(args, `--name=Domain Quic`) {
			t.Fatalf("%s: lost the first named profile: %v", id, args)
		}
	}
}

func TestExpandRequiresDirectories(t *testing.T) {
	s, _ := WindowsGet("alt")
	if _, err := Expand(s, Options{}); err == nil {
		t.Fatal("expected an error for empty dirs")
	}
}

func contains(values []string, want string) bool {
	for _, v := range values {
		if v == want {
			return true
		}
	}
	return false
}

// linuxRequiredIDs are the Flowseal 1.9.9a general*.bat strategies.
var linuxRequiredIDs = []string{
	"general",
	"alt", "alt2", "alt3", "alt4", "alt5", "alt6", "alt7", "alt8", "alt9", "alt10", "alt11", "alt12",
	"fake-tls-auto", "fake-tls-auto-alt", "fake-tls-auto-alt2", "fake-tls-auto-alt3",
	"simple-fake", "simple-fake-alt", "simple-fake-alt2",
}

func TestLinuxCatalog(t *testing.T) {
	all := LinuxAll()
	if len(all) != 20 {
		t.Fatalf("linux catalog size = %d, want 20", len(all))
	}

	seen := make(map[string]bool, len(all))
	for _, s := range all {
		if s.ID == "" || s.Name == "" || s.File == "" {
			t.Fatalf("linux strategy with empty id/name/file: %+v", s)
		}
		if seen[s.ID] {
			t.Fatalf("duplicate linux strategy id %q", s.ID)
		}
		seen[s.ID] = true
		if len(s.Args) == 0 {
			t.Fatalf("linux strategy %q has no args", s.ID)
		}
		if got, ok := LinuxGet(s.ID); !ok || got.Name != s.Name || got.File != s.File {
			t.Fatalf("LinuxGet(%q) = %+v, %v", s.ID, got, ok)
		}
		if !strings.HasPrefix(s.File, "general") || !strings.HasSuffix(s.File, ".bat") {
			t.Fatalf("linux strategy %q file = %q", s.ID, s.File)
		}
		tcp, udp := 0, 0
		for _, arg := range s.Args {
			if !strings.HasPrefix(arg, "--") {
				t.Fatalf("linux strategy %q: arg without -- prefix: %q", s.ID, arg)
			}
			if strings.ContainsAny(arg, "^\r\n\t") {
				t.Fatalf("linux strategy %q: raw cmd escape/control char in %q", s.ID, arg)
			}
			if strings.HasPrefix(arg, "--wf-tcp=") {
				tcp++
			}
			if strings.HasPrefix(arg, "--wf-udp=") {
				udp++
			}
		}
		if tcp != 1 || udp != 1 {
			t.Fatalf("linux strategy %q: --wf-tcp=%d --wf-udp=%d, want 1 each", s.ID, tcp, udp)
		}
	}

	for _, id := range linuxRequiredIDs {
		if !seen[id] {
			t.Fatalf("linux catalog missing required strategy %q", id)
		}
	}
	if got := len(seen); got != len(linuxRequiredIDs) {
		t.Fatalf("linux catalog has %d ids, required list has %d", got, len(linuxRequiredIDs))
	}
	// Windows-only strategies are absent on Linux.
	for _, id := range []string{"alt13", "alt14", "exp", "fake-tls-auto-alt4"} {
		if _, ok := LinuxGet(id); ok {
			t.Fatalf("linux catalog unexpectedly has Windows-only strategy %q", id)
		}
	}

	// Same id/name mapping as the Windows catalog.
	if g, _ := LinuxGet("general"); g.Name != "Стандартная" {
		t.Fatalf("linux general name = %q", g.Name)
	}
	if a, _ := LinuxGet("alt"); a.Name != "ALT" {
		t.Fatalf("linux alt name = %q", a.Name)
	}
	if f, _ := LinuxGet("fake-tls-auto"); f.Name != "FAKE TLS AUTO" {
		t.Fatalf("linux fake-tls-auto name = %q", f.Name)
	}
	if a, _ := LinuxGet("alt12"); a.Name != "ALT12" {
		t.Fatalf("linux alt12 name = %q", a.Name)
	}

	// cmd ^! escapes are stored unescaped, placeholders and quotes stay raw.
	f, _ := LinuxGet("fake-tls-auto")
	foundBang := false
	for _, arg := range f.Args {
		if arg == "--dpi-desync-fake-tls=!" {
			foundBang = true
		}
	}
	if !foundBang {
		t.Fatalf("linux fake-tls-auto: --dpi-desync-fake-tls=! missing from %v", f.Args)
	}
	a, _ := LinuxGet("alt")
	joined := strings.Join(a.Args, " ")
	for _, want := range []string{
		"--wf-tcp=80,443,2053,2083,2087,2096,8443,%GameFilterTCP%",
		"--wf-udp=443,19294-19344,50000-50100,%GameFilterUDP%",
		`--hostlist="%LISTS%list-general.txt"`,
		`--dpi-desync-fake-quic="%BIN%quic_initial_www_google_com.bin"`,
		"--filter-tcp=%GameFilterTCP%",
		"--filter-udp=%GameFilterUDP%",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("linux alt args missing %q", want)
		}
	}

	// Source metadata.
	src := LinuxSourceInfo()
	if src.Repo != "Flowseal/zapret-discord-youtube" ||
		src.Version != "1.9.9a" ||
		src.TagCommit != "ef19845a801e4e743f7bdfdbd58f9745c6adbd60" ||
		!strings.Contains(src.Engine, "nfqws") ||
		src.Fetched != "2026-12-30" {
		t.Fatalf("linux source metadata = %+v", src)
	}

	if got := len(LinuxIDs()); got != len(all) {
		t.Fatalf("LinuxIDs() len = %d", got)
	}
	if _, ok := LinuxGet("does-not-exist"); ok {
		t.Fatal("LinuxGet returned an unknown strategy")
	}

	// LinuxAll() must hand out copies.
	first := LinuxAll()
	first[0].Args[0] = "mutated"
	if LinuxAll()[0].Args[0] == "mutated" {
		t.Fatal("LinuxAll() leaks the embedded catalog")
	}
}

func TestDefaultStrategyGeneralExistsInBothCatalogs(t *testing.T) {
	if _, ok := WindowsGet("general"); !ok {
		t.Fatal("Windows catalog has no general strategy")
	}
	if _, ok := LinuxGet("general"); !ok {
		t.Fatal("Linux catalog has no general strategy")
	}
}

func TestPlatformCatalogSelection(t *testing.T) {
	wantAll := WindowsAll()
	wantSource := WindowsSourceInfo()
	wantFirst := wantAll[0]
	if runtime.GOOS == "linux" {
		wantAll = LinuxAll()
		wantSource = LinuxSourceInfo()
		wantFirst = wantAll[0]
	}

	got := All()
	if len(got) != len(wantAll) {
		t.Fatalf("All() len = %d, want %d on %s", len(got), len(wantAll), runtime.GOOS)
	}
	if got[0].ID != wantFirst.ID || got[0].Name != wantFirst.Name {
		t.Fatalf("All()[0] = %+v, want %+v on %s", got[0], wantFirst, runtime.GOOS)
	}
	if SourceInfo() != wantSource {
		t.Fatalf("SourceInfo() = %+v, want %+v on %s", SourceInfo(), wantSource, runtime.GOOS)
	}
	if len(IDs()) != len(wantAll) {
		t.Fatalf("IDs() len = %d, want %d", len(IDs()), len(wantAll))
	}
	if s, ok := Get(wantFirst.ID); !ok || s.Name != wantFirst.Name {
		t.Fatalf("Get(%q) = %+v, %v", wantFirst.ID, s, ok)
	}
}
