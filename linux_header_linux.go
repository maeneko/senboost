//go:build linux

package main

import (
	"bytes"
	_ "embed"
	"fmt"
	"image/png"
	"log/slog"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// linuxHeaderIcon is the 64px app icon drawn in the GTK header bar.
//
//go:embed build/linux/icons/64x64.png
var linuxHeaderIcon []byte

/*
Linux window title bar: GTK's own GtkHeaderBar, but with the app icon.

GTK 4 dropped per-window icons (gtk_window_set_icon_* is gone; the purego
backend's setIcon is a no-op), so the default CSD title bar shows only the
title and the window buttons. A GtkHeaderBar installed with
gtk_window_set_titlebar keeps everything native — theme, window controls in
the user's decoration layout, drag, double-click to maximise, edge resizing —
and lets us pack the SenBoost icon on the left.

Wails does not expose the GtkWindow pointer on Linux. The backend already runs
with libgtk-4 loaded (purego or cgo), so the few needed functions are bound
with purego and gtk_window_list_toplevels() finds our window by its title.
Every GTK call runs on the GTK main thread through application.InvokeSync.
If anything goes wrong the default GTK title bar simply stays in place.
*/

// GTK enum values (gtkenums.h).
const (
	gtkAlignCenter       int32 = 3
	gtkContentFitContain int32 = 1

	// gdkMemoryRGBA8 is GdkMemoryFormat's GDK_MEMORY_R8G8B8A8_PREMULTIPLIED
	// (gdk/gdkenums.h); Go's image.RGBA already stores premultiplied pixels.
	gdkMemoryRGBA8 int32 = 2
)

// gList mirrors GLib's GList (three pointers).
type gList struct {
	data unsafe.Pointer
	next *gList
	prev *gList
}

type linuxGTK struct {
	listToplevels        func() *gList
	listFree             func(list *gList)
	windowGetTitle       func(window uintptr) string
	windowSetTitlebar    func(window, titlebar uintptr)
	headerBarNew         func() uintptr
	headerBarPackStart   func(bar, child uintptr)
	headerBarSetTitle    func(bar, title uintptr)
	headerBarShowButtons func(bar uintptr, show int32)
	pictureNewForFile    func(filename string) uintptr
	pictureNew           func() uintptr
	pictureSetPaintable  func(picture, paintable uintptr)
	memoryTextureNew     func(width, height int32, format int32, data, stride uintptr) uintptr
	bytesNew             func(data unsafe.Pointer, size uintptr) uintptr
	objectUnref          func(obj uintptr)
	pictureSetContentFit func(picture uintptr, fit int32)
	labelNew             func(text string) uintptr
	labelSetText         func(label uintptr, text string)
	widgetSetSizeRequest func(widget uintptr, width, height int32)
	widgetSetHAlign      func(widget uintptr, align int32)
	widgetSetVAlign      func(widget uintptr, align int32)
	widgetSetHExpand     func(widget uintptr, expand int32)
	widgetSetVExpand     func(widget uintptr, expand int32)
	widgetSetMarginStart func(widget uintptr, margin int32)
	widgetSetMarginEnd   func(widget uintptr, margin int32)
}

var (
	linuxGTKOnce sync.Once
	linuxGTKLib  *linuxGTK
	linuxGTKErr  error

	// headerBarLabel is the title label of the installed header bar (0 when
	// no bar was installed). Written and read on the GTK main thread only.
	headerBarLabel uintptr
)

// dlopenFirst opens the first shared library name that the loader resolves.
func dlopenFirst(names ...string) (uintptr, error) {
	var lastErr error
	for _, name := range names {
		lib, err := purego.Dlopen(name, purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err == nil {
			return lib, nil
		}
		lastErr = err
	}
	return 0, lastErr
}

func loadLinuxGTK() (*linuxGTK, error) {
	linuxGTKOnce.Do(func() {
		gtk, err := purego.Dlopen("libgtk-4.so.1", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			gtk, err = purego.Dlopen("libgtk-4.so", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		}
		if err != nil {
			linuxGTKErr = fmt.Errorf("libgtk-4: %w", err)
			return
		}
		glib, err := purego.Dlopen("libglib-2.0.so.0", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		if err != nil {
			glib, err = purego.Dlopen("libglib-2.0.so", purego.RTLD_NOW|purego.RTLD_GLOBAL)
		}
		if err != nil {
			linuxGTKErr = fmt.Errorf("libglib-2.0: %w", err)
			return
		}
		g := &linuxGTK{}
		bindings := []struct {
			out  any
			lib  uintptr
			name string
		}{
			{&g.listToplevels, gtk, "gtk_window_list_toplevels"},
			{&g.listFree, glib, "g_list_free"},
			{&g.windowGetTitle, gtk, "gtk_window_get_title"},
			{&g.windowSetTitlebar, gtk, "gtk_window_set_titlebar"},
			{&g.headerBarNew, gtk, "gtk_header_bar_new"},
			{&g.headerBarPackStart, gtk, "gtk_header_bar_pack_start"},
			{&g.headerBarSetTitle, gtk, "gtk_header_bar_set_title_widget"},
			{&g.headerBarShowButtons, gtk, "gtk_header_bar_set_show_title_buttons"},
			{&g.pictureNewForFile, gtk, "gtk_picture_new_for_filename"},
			{&g.pictureNew, gtk, "gtk_picture_new"},
			{&g.pictureSetPaintable, gtk, "gtk_picture_set_paintable"},
			{&g.memoryTextureNew, gtk, "gdk_memory_texture_new"},
			{&g.bytesNew, glib, "g_bytes_new"},
			{&g.pictureSetContentFit, gtk, "gtk_picture_set_content_fit"},
			{&g.labelNew, gtk, "gtk_label_new"},
			{&g.labelSetText, gtk, "gtk_label_set_text"},
			{&g.widgetSetSizeRequest, gtk, "gtk_widget_set_size_request"},
			{&g.widgetSetHAlign, gtk, "gtk_widget_set_halign"},
			{&g.widgetSetVAlign, gtk, "gtk_widget_set_valign"},
			{&g.widgetSetHExpand, gtk, "gtk_widget_set_hexpand"},
			{&g.widgetSetVExpand, gtk, "gtk_widget_set_vexpand"},
			{&g.widgetSetMarginStart, gtk, "gtk_widget_set_margin_start"},
			{&g.widgetSetMarginEnd, gtk, "gtk_widget_set_margin_end"},
		}
		for _, b := range bindings {
			sym, err := purego.Dlsym(b.lib, b.name)
			if err != nil {
				linuxGTKErr = fmt.Errorf("%s: %w", b.name, err)
				return
			}
			purego.RegisterFunc(b.out, sym)
		}
		// g_object_unref lives in libgobject-2.0, not libglib-2.0. It is only
		// used to drop the temporary GdkTexture/GeglBytes after the picture
		// takes its own reference, so a missing symbol must not cost us the
		// icon or the header bar: fall back to a no-op (the objects then stay
		// alive for the lifetime of the process).
		g.objectUnref = func(uintptr) {}
		if gobject, err := dlopenFirst("libgobject-2.0.so.0", "libgobject-2.0.so"); err == nil {
			if sym, err := purego.Dlsym(gobject, "g_object_unref"); err == nil {
				purego.RegisterFunc(&g.objectUnref, sym)
			}
		}
		linuxGTKLib = g
	})
	return linuxGTKLib, linuxGTKErr
}

// installLinuxHeaderBar replaces the window's default GTK title bar with a
// native GtkHeaderBar that carries the app icon. It is called once from a
// goroutine right after the Wails window is created; InvokeSync waits for the
// GTK main loop to run the actual GTK calls.
func installLinuxHeaderBar() error {
	g, err := loadLinuxGTK()
	if err != nil {
		return err
	}
	iconPath, err := writeLinuxHeaderIcon()
	if err != nil {
		return err
	}
	var applyErr error
	application.InvokeSync(func() {
		applyErr = g.install(iconPath)
	})
	return applyErr
}

// updateLinuxHeaderTitle keeps the header bar label in step with the window
// title when the same window turns from the installer into the app.
func updateLinuxHeaderTitle(title string) {
	if title == "" {
		return
	}
	application.InvokeSync(func() {
		if linuxGTKLib == nil || headerBarLabel == 0 {
			return
		}
		linuxGTKLib.labelSetText(headerBarLabel, title)
	})
}

func (g *linuxGTK) install(iconPath string) error {
	win, title, ok := g.findWindow()
	if !ok {
		return fmt.Errorf("gtk window not found")
	}
	bar := g.headerBarNew()
	if bar == 0 {
		return fmt.Errorf("gtk_header_bar_new returned NULL")
	}

	// The icon: 20px logical size, centered in the bar's start slot, a touch
	// of left margin so it lines up with the content below.
	//
	// The icon comes from memory: the embedded PNG is decoded by Go and handed
	// to gdk_memory_texture_new, which needs no gdk-pixbuf loader, no temp
	// file and no async load. Loading the PNG by path showed the "missing
	// image" glyph on Fedora, where the gdk-pixbuf PNG loader is not always
	// available to a purego process. The path loader stays as a fallback.
	icon := g.newMemoryIcon()
	if icon == 0 {
		slog.Warn("linux header bar: memory icon failed, loading from file", "path", iconPath)
		icon = g.pictureNewForFile(iconPath)
	}
	if icon != 0 {
		g.pictureSetContentFit(icon, gtkContentFitContain)
		g.widgetSetSizeRequest(icon, 20, 20)
		g.widgetSetHAlign(icon, gtkAlignCenter)
		g.widgetSetVAlign(icon, gtkAlignCenter)
		g.widgetSetHExpand(icon, 0)
		g.widgetSetVExpand(icon, 0)
		g.widgetSetMarginStart(icon, 10)
		g.widgetSetMarginEnd(icon, 4)
		g.headerBarPackStart(bar, icon)
	}

	if title == "" {
		title = "SenBoost"
	}
	label := g.labelNew(title)
	g.headerBarSetTitle(bar, label)
	headerBarLabel = label

	// Window controls (minimise, maximise, close) follow the desktop's
	// decoration layout, exactly like the default GTK title bar.
	g.headerBarShowButtons(bar, 1)
	g.windowSetTitlebar(win, bar)
	return nil
}

// newMemoryIcon builds a GtkPicture from the embedded PNG decoded in Go.
func (g *linuxGTK) newMemoryIcon() uintptr {
	pixels, width, height, err := linuxHeaderPixels()
	if err != nil {
		slog.Warn("linux header bar: decode icon", "error", err)
		return 0
	}
	data := g.bytesNew(unsafe.Pointer(&pixels[0]), uintptr(len(pixels)))
	goruntime.KeepAlive(pixels)
	if data == 0 {
		slog.Warn("linux header bar: g_bytes_new returned NULL")
		return 0
	}
	texture := g.memoryTextureNew(int32(width), int32(height), gdkMemoryRGBA8, data, uintptr(width*4))
	g.objectUnref(data)
	if texture == 0 {
		slog.Warn("linux header bar: gdk_memory_texture_new returned NULL", "width", width, "height", height)
		return 0
	}
	picture := g.pictureNew()
	if picture == 0 {
		g.objectUnref(texture)
		return 0
	}
	g.pictureSetPaintable(picture, texture)
	g.objectUnref(texture)
	slog.Info("linux header bar: icon from memory", "width", width, "height", height)
	return picture
}

// linuxHeaderPixels decodes the embedded PNG into premultiplied RGBA8 rows.
func linuxHeaderPixels() ([]byte, int, int, error) {
	img, err := png.Decode(bytes.NewReader(linuxHeaderIcon))
	if err != nil {
		return nil, 0, 0, err
	}
	bounds := img.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width <= 0 || height <= 0 {
		return nil, 0, 0, fmt.Errorf("empty icon image")
	}
	out := make([]byte, width*height*4)
	offset := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := img.At(x, y).RGBA()
			out[offset] = byte(r >> 8)
			out[offset+1] = byte(g >> 8)
			out[offset+2] = byte(b >> 8)
			out[offset+3] = byte(a >> 8)
			offset += 4
		}
	}
	return out, width, height, nil
}

// findWindow returns this process's SenBoost window and its title. The app
// creates exactly one window; if several exist the one titled "SenBoost…"
// wins (dialog windows have their own titles).
func (g *linuxGTK) findWindow() (uintptr, string, bool) {
	list := g.listToplevels()
	if list == nil {
		return 0, "", false
	}
	defer g.listFree(list)
	var first uintptr
	var firstTitle string
	for l := list; l != nil; l = l.next {
		win := uintptr(l.data)
		if win == 0 {
			continue
		}
		title := g.windowGetTitle(win)
		if strings.HasPrefix(title, "SenBoost") {
			return win, title, true
		}
		if first == 0 {
			first, firstTitle = win, title
		}
	}
	return first, firstTitle, first != 0
}

// writeLinuxHeaderIcon writes the embedded PNG to a per-user temp file so
// GTK can load it with gtk_picture_new_for_filename.
func writeLinuxHeaderIcon() (string, error) {
	path := filepath.Join(os.TempDir(), fmt.Sprintf("senboost-header-icon-%d.png", os.Getuid()))
	if err := os.WriteFile(path, linuxHeaderIcon, 0o600); err != nil {
		return "", fmt.Errorf("write header icon: %w", err)
	}
	return path, nil
}
