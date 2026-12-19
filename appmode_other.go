//go:build !darwin

package main

// Only the Mac app has a Finder mode; elsewhere no arguments means "start".
func appModeRequested(args []string) bool { return false }

func runAppMode() {}
