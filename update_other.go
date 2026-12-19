//go:build !darwin && !windows

package main

import (
	"context"
	"errors"
)

// On Linux ScanDrop usually runs in Docker; update the image instead.
func autoUpdateDefault() bool { return false }

func installUpdate(ctx context.Context, data []byte, f manifestFile) error {
	return errors.New("automatisch bijwerken is hier niet beschikbaar; werk bij via Docker of een nieuwe download")
}

func afterUpdate() {}

func cleanupAfterUpdate() {}

func restartService() error {
	return errors.New("start ScanDrop zelf opnieuw")
}
