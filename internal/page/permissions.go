package page

import (
	"context"
	"fmt"
	"slices"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

// Permission prompts (camera, position, notifications and the like) have no one to answer them in a browser the daemon runs, and a page that gets a prompt must not wait for one.

// permissionNames maps each name of the settings.Permissions set to the browser's own permission types.
var permissionNames = map[string][]string{
	"camera":        {"camera"},
	"microphone":    {"microphone"},
	"geolocation":   {"geolocation"},
	"notifications": {"notifications"},
	"clipboard":     {"clipboard-read", "clipboard-write"},
	"midi":          {"midi"},
	"sensors":       {"accelerometer", "gyroscope", "magnetometer", "ambient-light-sensor"},
}

// alwaysDenied are permissions that no setting grants: a page may not capture the screen, place windows, watch for idling, use NFC or list fonts.
var alwaysDenied = []string{"display-capture", "window-management", "idle-detection", "nfc", "local-fonts"}

// KnownPermission reports whether name is one of the names the permissions setting may hold, which SetPermissions can grant.
func KnownPermission(name string) bool {
	_, ok := permissionNames[name]
	return ok
}

// SetPermissions sets the permissions of a browser context ("" for a browser's default one): those of granted (names of the settings) to granted, every other to denied.
func SetPermissions(ctx context.Context, conn *cdp.Conn, contextID string, granted []string) error {
	set := func(name, setting string) error {
		params := map[string]any{"permission": map[string]any{"name": name}, "setting": setting}
		if contextID != "" {
			params["browserContextId"] = contextID
		}
		return conn.Browser().Call(ctx, "Browser.setPermission", params, nil)
	}
	for _, name := range sortedNames() {
		setting := "denied"
		if slices.Contains(granted, name) {
			setting = "granted"
		}
		for _, perm := range permissionNames[name] {
			if err := set(perm, setting); err != nil {
				return fmt.Errorf("page: permission %s: %w", name, err)
			}
		}
	}
	for _, perm := range alwaysDenied {
		_ = set(perm, "denied")
	}
	return nil
}

func sortedNames() []string {
	names := make([]string, 0, len(permissionNames))
	for name := range permissionNames {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}
