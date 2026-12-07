package settings

import "encoding/json"

const WarmBrowserName = "warmBrowser"

// DefaultWarmBrowser is whether the daemon keeps a shared browser ready while it runs, so that a
// session without a profile (an ephemeral one, a light profile's, a fork) opens as a new context in it
// instead of waiting for a browser to start.
const DefaultWarmBrowser = true

func WarmBrowser(raw string, ok bool) bool {
	if !ok {
		return DefaultWarmBrowser
	}
	var on bool
	if err := json.Unmarshal([]byte(raw), &on); err != nil {
		return DefaultWarmBrowser
	}
	return on
}
