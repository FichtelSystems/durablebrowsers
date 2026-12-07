package mcpserver

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

// Only core and full keep a server: a list set gets one for its request, so that keys with ever new lists do not grow the daemon's memory.
func TestServerCacheKeepsOnlyNamedSets(t *testing.T) {
	made := 0
	c := &serverCache{make: func(string) *mcp.Server {
		made++
		return mcp.NewServer(&mcp.Implementation{Name: "t"}, nil)
	}}
	core := c.of(tools.SetCore)
	if c.of("") != core || c.of(tools.SetCore) != core {
		t.Error("core is not kept")
	}
	full := c.of(tools.SetFull)
	if c.of(tools.SetFull) != full || full == core {
		t.Error("full is not kept apart")
	}
	for i := range 100 {
		c.of(fmt.Sprintf("browser_open,tool_%d", i))
	}
	if a, b := c.of("browser_open"), c.of("browser_open"); a == b {
		t.Error("a list set's server was kept")
	}
	if len(c.named) != 2 || made != 104 {
		t.Errorf("%d servers kept, %d made; want 2 kept, 104 made", len(c.named), made)
	}
}

// The core list as a client receives it: the JSON of each tool as newServer builds it, and the server's instructions.
func TestCoreListOnTheWire(t *testing.T) {
	chars, full := len(instructions), 0
	for _, tool := range tools.Of(tools.SetFull) {
		data, err := json.Marshal(mcpTool(tool))
		if err != nil {
			t.Fatal(err)
		}
		full += len(data)
		set := "full"
		if tool.In(tools.SetCore) {
			set, chars = "core", chars+len(data)
		}
		t.Logf("%s (%s): %d characters, about %d tokens", tool.Name, set, len(data), len(data)/4)
	}
	t.Logf("instructions: %d characters, about %d tokens", len(instructions), len(instructions)/4)
	t.Logf("the core list on the wire: %d characters, about %d tokens; full: about %d", chars, chars/4, (full+len(instructions))/4)
	if got, err := CoreListChars(); err != nil || got != chars {
		t.Errorf("CoreListChars (what the bench reports) is %d, %v; the test counted %d", got, err, chars)
	}
	if chars >= 4*2000 { // under 2000 tokens, as the bench and the plan say
		t.Errorf("the core list on the wire is about %d tokens: the budget is under 2000", chars/4)
	}
}
