//go:build !windows

package main

import "errors"

func trayAvailable() error {
	return errors.New("the tray is Windows only: here `durablebrowsers open` shows the page and `durablebrowsers stop` stops the daemon")
}

func runTray(*trayApp, error) error { return trayAvailable() }
