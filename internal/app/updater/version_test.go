package updater

import "testing"

func TestParseSemverAcceptsTags(t *testing.T) {
	cases := []struct {
		in   string
		want Semver
	}{
		{"1.2.3", Semver{1, 2, 3}},
		{"v1.2.3", Semver{1, 2, 3}},
		{"V1.2.3", Semver{1, 2, 3}},
		{"  v1.2.3  ", Semver{1, 2, 3}},
		{"1.2", Semver{1, 2, 0}},
		{"1", Semver{1, 0, 0}},
		{"v1.0.0", Semver{1, 0, 0}},
		{"0.6.2", Semver{0, 6, 2}},
		{"1.0.0-rc1", Semver{1, 0, 0}},
		{"1.2-beta", Semver{1, 2, 0}},
		{"v2.0.0-beta.1+build.5", Semver{2, 0, 0}},
		{"10.20.30", Semver{10, 20, 30}},
	}
	for _, tc := range cases {
		got, err := ParseSemver(tc.in)
		if err != nil {
			t.Errorf("ParseSemver(%q) error = %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("ParseSemver(%q) = %+v, want %+v", tc.in, got, tc.want)
		}
	}
}

func TestParseSemverRejectsGarbage(t *testing.T) {
	for _, in := range []string{"", "v", "V", "abc", "1.x.3", "1..3", "1.2.3.4", "-1.0.0", "1.2.3 extra", "v1.2.3.4"} {
		if got, err := ParseSemver(in); err == nil {
			t.Errorf("ParseSemver(%q) = %+v, want error", in, got)
		}
	}
}

func TestCompareSemver(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"v1.0.0", "1.0.0", 0},
		{"1.0.1", "1.0.0", 1},
		{"0.6.2", "1.0.0", -1},
		{"1.10.0", "1.9.9", 1},
		{"2.0.0", "1.99.99", 1},
		{"1.2", "1.2.0", 0},
	}
	for _, tc := range cases {
		a, err := ParseSemver(tc.a)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.a, err)
		}
		b, err := ParseSemver(tc.b)
		if err != nil {
			t.Fatalf("parse %q: %v", tc.b, err)
		}
		if got := CompareSemver(a, b); got != tc.want {
			t.Errorf("CompareSemver(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
}

func TestParseChecksums(t *testing.T) {
	hashA := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	hashB := "ABCDEFABCDEFABCDEFABCDEFABCDEFABCDEFABCDEFABCDEFABCDEFABCDEFABCD"
	data := "garbage line\r\n" +
		hashA + "  build/windows/nsis/SenBoost-Setup.exe\r\n" +
		hashB + " *dist/SenBoost-Setup.run\n" +
		hashA + "  C:\\work\\out\\SenBoost-Setup.exe\n" +
		"notahash  file.txt\n" +
		hashA + "  too-many-columns.txt extra\n"
	sums := parseChecksums([]byte(data))

	if got := lookupChecksum(sums, "SenBoost-Setup.exe"); got != hashA {
		t.Errorf("exe basename lookup = %q, want %q", got, hashA)
	}
	if got := lookupChecksum(sums, "senboost-setup.EXE"); got != hashA {
		t.Errorf("case-insensitive lookup = %q, want %q", got, hashA)
	}
	if got := lookupChecksum(sums, "dir/SenBoost-Setup.run"); got != "abcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcdefabcd" {
		t.Errorf("star lookup = %q", got)
	}
	if got := lookupChecksum(sums, "too-many-columns.txt"); got != hashA {
		t.Errorf("extra columns lookup = %q, want %q", got, hashA)
	}
	if got := lookupChecksum(sums, "missing.exe"); got != "" {
		t.Errorf("missing lookup = %q, want empty", got)
	}
}
