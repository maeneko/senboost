package strategies

import (
	"os"
	"path/filepath"
	"reflect"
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
	all := All()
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
		if got, ok := Get(s.ID); !ok || got.Name != s.Name {
			t.Fatalf("Get(%q) = %+v, %v", s.ID, got, ok)
		}
	}

	if got := len(IDs()); got != len(all) {
		t.Fatalf("IDs() len = %d", got)
	}
	if _, ok := Get("does-not-exist"); ok {
		t.Fatal("Get returned an unknown strategy")
	}

	// All() must hand out copies.
	first := All()
	first[0].Args[0] = "mutated"
	if All()[0].Args[0] == "mutated" {
		t.Fatal("All() leaks the embedded catalog")
	}
}

func TestExpandLeavesNoPlaceholders(t *testing.T) {
	opts := testOptions(t)
	for _, s := range All() {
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
	s, ok := Get("alt")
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
		`--lua-init=@"` + lua + `wssize-compensate.lua"`,
		`--lua-init=@"` + lua + `wssize-retry.lua"`,
		`--lua-init=@"` + lua + `blobs.lua"`,
		`--lua-init=@"` + lua + `zapret-lib.lua"`,
		`--lua-init=@"` + lua + `zapret-antidpi.lua"`,
		"--template=i",
		`--ipset-exclude="` + lists + `ipset-exclude.txt"`,
		`--ipset-exclude="` + lists + `ipset-exclude-user.txt"`,
		"--new",
		"--template=h",
		`--hostlist-exclude="` + lists + `list-exclude.txt"`,
		`--hostlist-exclude="` + lists + `list-exclude-user.txt"`,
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
		if strings.HasPrefix(arg, `--name="`) && firstNameAt == -1 {
			firstNameAt = i
		}
	}
	if wsAt == -1 || firstNameAt == -1 || wsAt >= firstNameAt {
		t.Fatalf("GooglevideoWS block at %d, first profile name at %d", wsAt, firstNameAt)
	}

	// The profile ends with --new immediately before the first named profile.
	if args[firstNameAt-1] != "--new" || args[firstNameAt] != `--name="Domain Quic"` {
		t.Fatalf("unexpected profile boundary: %v", args[firstNameAt-1:firstNameAt+1])
	}
}

func TestExpandGeneralGolden(t *testing.T) {
	opts := testOptions(t)
	opts.GameFilterTCP = "1024-65535"
	opts.GameFilterUDP = "1024-65535"

	s, ok := Get("general")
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
		s, _ := Get(id)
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
		if !contains(args, `--name="Domain Quic"`) {
			t.Fatalf("%s: lost the first named profile: %v", id, args)
		}
	}
}

func TestExpandRequiresDirectories(t *testing.T) {
	s, _ := Get("alt")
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
