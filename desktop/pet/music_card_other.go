//go:build !linux || android

package main

func configureLinuxDisplayEnv() {}

func configureNonFocusableOverlayWindow(uintptr) {}
