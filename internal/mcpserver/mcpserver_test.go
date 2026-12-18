package mcpserver

import (
	"encoding/json"
	"fmt"
	"strings"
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
	core := instructionsFor(tools.SetCore)
	chars, full := len(core), 0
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
	t.Logf("instructions: %d characters, about %d tokens; for core %d, about %d", len(instructions), len(instructions)/4, len(core), len(core)/4)
	t.Logf("the core list on the wire: %d characters, about %d tokens; full: about %d", chars, chars/4, (full+len(instructions))/4)
	if got, err := CoreListChars(); err != nil || got != chars {
		t.Errorf("CoreListChars (what the bench reports) is %d, %v; the test counted %d", got, err, chars)
	}
	if chars >= 4*2600 { // under 2600 tokens, as the bench and the plan say
		t.Errorf("the core list on the wire is about %d tokens: the budget is under 2600", chars/4)
	}
}

// A key short of full is told what full adds and who widens it; a full key is told nothing of sets.
func TestInstructionsNameWhatFullAdds(t *testing.T) {
	if got := instructionsFor(tools.SetFull); got != instructions {
		t.Errorf("full: %q", got)
	}
	core := instructionsFor(tools.SetCore)
	if instructionsFor("") != core || !strings.Contains(core, "Your key has the core tools") || !strings.Contains(core, "durablebrowsers key tools") {
		t.Errorf("core: %q", core)
	}
	for _, name := range tools.Beyond(tools.SetFull, tools.SetCore) {
		if !strings.Contains(core, " "+strings.TrimPrefix(name, "browser_")) {
			t.Errorf("core's instructions do not name %s: %q", name, core)
		}
	}
	for _, name := range []string{"hover", "scroll", "viewport", "navigate"} {
		if strings.Contains(core, " "+name+",") || strings.Contains(core, " "+name+":") {
			t.Errorf("core's instructions name %s, which core has: %q", name, core)
		}
	}
	list := instructionsFor("browser_navigate,browser_snapshot")
	if !strings.Contains(list, "Your key has a list of tools") || !strings.Contains(list, " click,") || !strings.Contains(list, " hover,") {
		t.Errorf("a list: %q", list)
	}
	if none := instructionsFor("-"); !strings.Contains(none, "Your key has no tools") {
		t.Errorf("no tools: %q", none)
	}
}
