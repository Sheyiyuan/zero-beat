//go:build linux && !android

package main

import (
	"os"
	"strings"
	"sync"

	"github.com/ebitengine/purego"
)

// configureLinuxDisplayEnv disables Mesa GLX DRI3 Present when running GTK3 under XWayland
// (WAYLAND_DISPLAY set + GDK_BACKEND=x11), avoiding indefinite xcb_wait_for_special_event
// freezes while preserving Intel/AMD hardware OpenGL acceleration.
// Respects any explicit LIBGL_DRI3_DISABLE value set by the caller.
func configureLinuxDisplayEnv() {
	if _, explicit := os.LookupEnv("LIBGL_DRI3_DISABLE"); explicit {
		return
	}
	if strings.TrimSpace(os.Getenv("WAYLAND_DISPLAY")) == "" {
		return
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("GDK_BACKEND")), "x11") {
		_ = os.Setenv("LIBGL_DRI3_DISABLE", "1")
	}
}

const gdkWindowTypeHintNotification int32 = 11 // GDK_WINDOW_TYPE_HINT_NOTIFICATION

var (
	gtkOverlayOnce               sync.Once
	gtkOverlaySetAcceptFocus     func(win uintptr, setting bool)
	gtkOverlaySetFocusOnMap      func(win uintptr, setting bool)
	gtkOverlaySetTypeHint        func(win uintptr, hint int32)
	gtkOverlaySetSkipPagerHint   func(win uintptr, setting bool)
	gtkOverlaySetSkipTaskbarHint func(win uintptr, setting bool)
)

func loadGTKOverlayFuncs() {
	gtkOverlayOnce.Do(func() {
		lib, err := purego.Dlopen("libgtk-3.so.0", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
		if err != nil {
			return
		}
		register := func(fnPtr any, sym string) {
			if _, err := purego.Dlsym(lib, sym); err == nil {
				purego.RegisterLibFunc(fnPtr, lib, sym)
			}
		}
		register(&gtkOverlaySetAcceptFocus, "gtk_window_set_accept_focus")
		register(&gtkOverlaySetFocusOnMap, "gtk_window_set_focus_on_map")
		register(&gtkOverlaySetTypeHint, "gtk_window_set_type_hint")
		register(&gtkOverlaySetSkipPagerHint, "gtk_window_set_skip_pager_hint")
		register(&gtkOverlaySetSkipTaskbarHint, "gtk_window_set_skip_taskbar_hint")
	})
}

// configureNonFocusableOverlayWindow marks the GtkWindow as a non-focusable notification overlay
// before it is mapped, preventing X11/KWin from stealing keyboard focus (or blurring Zero's menu)
// when the Galgame music card slides in or is clicked.
func configureNonFocusableOverlayWindow(handle uintptr) {
	if handle == 0 {
		return
	}
	loadGTKOverlayFuncs()
	if gtkOverlaySetTypeHint != nil {
		gtkOverlaySetTypeHint(handle, gdkWindowTypeHintNotification)
	}
	if gtkOverlaySetAcceptFocus != nil {
		gtkOverlaySetAcceptFocus(handle, false)
	}
	if gtkOverlaySetFocusOnMap != nil {
		gtkOverlaySetFocusOnMap(handle, false)
	}
	if gtkOverlaySetSkipPagerHint != nil {
		gtkOverlaySetSkipPagerHint(handle, true)
	}
	if gtkOverlaySetSkipTaskbarHint != nil {
		gtkOverlaySetSkipTaskbarHint(handle, true)
	}
}
