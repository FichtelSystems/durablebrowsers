package tools

import (
	"context"
	"encoding/json"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

// Every tool takes it, also one whose schema does not show it; arguments that do not decode are the tool's to
// refuse.
func withWait(ctx context.Context, args json.RawMessage) context.Context {
	return host.WithWait(ctx, waitOf(args))
}

func waitOf(args json.RawMessage) time.Duration {
	var a struct {
		Wait *float64 `json:"wait"`
	}
	d := host.DefaultWait
	if json.Unmarshal(args, &a) == nil && a.Wait != nil {
		d = time.Duration(min(max(*a.Wait, 0), host.MaxWait.Seconds()) * float64(time.Second))
	}
	return d
}
