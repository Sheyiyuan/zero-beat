//go:build linux && !android

package main

import (
	"os"
	"strings"
)

// configureLinuxDisplayEnv disables Mesa GLX DRI3 Present when running GTK under XWayland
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
