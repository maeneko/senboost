package setup

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// DesktopAppID is the Linux application id (also the Wails ApplicationID).
// GNOME and other launchers match a window to its desktop entry by this id, so
// the entry and its icons are named after it.
const DesktopAppID = "com.senboost.app"

// DesktopFileName is the installed XDG desktop entry name.
const DesktopFileName = DesktopAppID + ".desktop"

// desktopIconSizes lists the hicolor theme sizes the Linux payload provides,
// largest first. Payload files are named <size>.png under assets/icons/.
var desktopIconSizes = []string{"256x256", "128x128", "64x64", "48x48", "32x32"}

// desktopEntry renders the XDG desktop entry for the installed GUI so the
// launcher shows the SenBoost icon and name (GTK4 has no per-window icon API
// and takes the icon from this entry).
func desktopEntry(appPath string) string {
	var b strings.Builder
	b.WriteString("[Desktop Entry]\n")
	b.WriteString("Type=Application\n")
	b.WriteString("Name=SenBoost\n")
	b.WriteString("Comment=Обход блокировок поверх zapret\n")
	b.WriteString("Exec=" + quoteDesktopExec(appPath) + "\n")
	b.WriteString("Icon=" + DesktopAppID + "\n")
	b.WriteString("Terminal=false\n")
	b.WriteString("Categories=Network;\n")
	b.WriteString("StartupNotify=false\n")
	return b.String()
}

// quoteDesktopExec quotes an Exec path that contains characters the
// desktop-entry spec treats specially (spaces, quotes, shell metacharacters).
func quoteDesktopExec(path string) string {
	if !strings.ContainsAny(path, " \t\n\"'\\><~|&;$*?#()`") {
		return path
	}
	escaped := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", "$", `\$`).Replace(path)
	return `"` + escaped + `"`
}

// installDesktopFiles writes the desktop entry and icons under root (/usr in
// production, a temp dir in tests). iconsDir may be empty or hold only some
// sizes: missing icons are skipped. Returns how many icons were installed.
func installDesktopFiles(root, appPath, iconsDir string) (int, error) {
	applications := filepath.Join(root, "share", "applications")
	if err := os.MkdirAll(applications, 0o755); err != nil {
		return 0, fmt.Errorf("create %s: %w", applications, err)
	}
	entryPath := filepath.Join(applications, DesktopFileName)
	if err := writeAtomic(entryPath, []byte(desktopEntry(appPath)), 0o644); err != nil {
		return 0, fmt.Errorf("write %s: %w", entryPath, err)
	}
	installed := 0
	for _, size := range desktopIconSizes {
		src := filepath.Join(iconsDir, size+".png")
		info, err := os.Stat(src)
		if err != nil || info.IsDir() {
			continue
		}
		dir := filepath.Join(root, "share", "icons", "hicolor", size, "apps")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return installed, fmt.Errorf("create %s: %w", dir, err)
		}
		if err := copyFileAtomic(src, filepath.Join(dir, DesktopAppID+".png"), 0o644); err != nil {
			return installed, fmt.Errorf("copy icon %s: %w", size, err)
		}
		installed++
	}
	return installed, nil
}

// removeDesktopFiles deletes the entry and every icon installDesktopFiles may
// have written; absent files are ignored.
func removeDesktopFiles(root string) {
	_ = os.Remove(filepath.Join(root, "share", "applications", DesktopFileName))
	for _, size := range desktopIconSizes {
		_ = os.Remove(filepath.Join(root, "share", "icons", "hicolor", size, "apps", DesktopAppID+".png"))
	}
}
