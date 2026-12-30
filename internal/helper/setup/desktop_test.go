package setup

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDesktopEntry(t *testing.T) {
	entry := desktopEntry("/opt/senboost/bin/senboost")
	for _, want := range []string{
		"[Desktop Entry]\n",
		"Type=Application\n",
		"Name=SenBoost\n",
		"Exec=/opt/senboost/bin/senboost\n",
		"Icon=" + DesktopAppID + "\n",
		"Terminal=false\n",
		"Categories=Network;\n",
	} {
		if !strings.Contains(entry, want) {
			t.Errorf("desktop entry missing %q:\n%s", want, entry)
		}
	}
}

func TestQuoteDesktopExec(t *testing.T) {
	cases := map[string]string{
		"/opt/senboost/bin/senboost": "/opt/senboost/bin/senboost",
		"/opt/my app/senboost":       `"/opt/my app/senboost"`,
		`/opt/a"b/senboost`:          `"/opt/a\"b/senboost"`,
		"/opt/a$b/senboost":          `"/opt/a\$b/senboost"`,
		"/opt/a`b/senboost":          "\"/opt/a\\`b/senboost\"",
	}
	for in, want := range cases {
		if got := quoteDesktopExec(in); got != want {
			t.Errorf("quoteDesktopExec(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInstallAndRemoveDesktopFiles(t *testing.T) {
	root := t.TempDir()
	icons := t.TempDir()
	for _, size := range desktopIconSizes {
		if err := os.WriteFile(filepath.Join(icons, size+".png"), []byte("png-"+size), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	count, err := installDesktopFiles(root, "/opt/senboost/bin/senboost", icons)
	if err != nil {
		t.Fatal(err)
	}
	if count != len(desktopIconSizes) {
		t.Fatalf("installed %d icons, want %d", count, len(desktopIconSizes))
	}
	entryPath := filepath.Join(root, "share", "applications", DesktopFileName)
	data, err := os.ReadFile(entryPath)
	if err != nil {
		t.Fatalf("desktop entry missing: %v", err)
	}
	if !strings.Contains(string(data), "Exec=/opt/senboost/bin/senboost\n") {
		t.Fatalf("entry has wrong Exec:\n%s", data)
	}
	for _, size := range desktopIconSizes {
		iconPath := filepath.Join(root, "share", "icons", "hicolor", size, "apps", DesktopAppID+".png")
		if b, err := os.ReadFile(iconPath); err != nil || string(b) != "png-"+size {
			t.Fatalf("icon %s = %q, %v", size, b, err)
		}
	}

	removeDesktopFiles(root)
	if _, err := os.Stat(entryPath); !os.IsNotExist(err) {
		t.Fatalf("entry still present after remove: %v", err)
	}
	for _, size := range desktopIconSizes {
		iconPath := filepath.Join(root, "share", "icons", "hicolor", size, "apps", DesktopAppID+".png")
		if _, err := os.Stat(iconPath); !os.IsNotExist(err) {
			t.Fatalf("icon %s still present after remove: %v", size, err)
		}
	}
	// Removing twice (or without anything installed) must be a no-op.
	removeDesktopFiles(root)
}

func TestInstallDesktopFilesSkipsMissingIcons(t *testing.T) {
	root := t.TempDir()
	icons := t.TempDir()
	if err := os.WriteFile(filepath.Join(icons, "256x256.png"), []byte("big"), 0o644); err != nil {
		t.Fatal(err)
	}
	count, err := installDesktopFiles(root, "/usr/bin/senboost", icons)
	if err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("installed %d icons, want 1", count)
	}
	if _, err := os.Stat(filepath.Join(root, "share", "applications", DesktopFileName)); err != nil {
		t.Fatalf("desktop entry missing: %v", err)
	}
}

func TestInstallDesktopFilesWithoutIconsDir(t *testing.T) {
	root := t.TempDir()
	count, err := installDesktopFiles(root, "/usr/bin/senboost", filepath.Join(root, "no-such-icons"))
	if err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("installed %d icons, want 0", count)
	}
	if _, err := os.Stat(filepath.Join(root, "share", "applications", DesktopFileName)); err != nil {
		t.Fatalf("desktop entry missing: %v", err)
	}
}
