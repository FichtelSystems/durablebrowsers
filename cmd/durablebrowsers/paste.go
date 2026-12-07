package main

import (
	"encoding/json"
	"fmt"
	"strings"
)

// pasteLines are the lines a client pastes to reach this daemon, the stdio bridge first (it sends the
// folder as the project on its own, starts the daemon when none runs and reads its key from a file),
// then the clients that must use HTTP, each with the client's label in the path (/mcp/c/<label>), so
// that the log and the app say which client called. key is the secret, or a placeholder when none was
// made yet. keyFile is the file that holds it: when set, no line holds the secret and the HTTP lines
// read it from the file.
func pasteLines(base, key, client, keyFile string) string {
	url := base + "/mcp/c/" + client
	file := "<file with the key>"
	bearer := key
	envKey := key
	if keyFile != "" {
		file = shellWord(keyFile)
		bearer = "$(cat " + file + ")"
		envKey = "${" + keyEnv + "}"
	}
	mcpJSON := func(indent string) string {
		b, _ := json.MarshalIndent(map[string]any{"mcpServers": map[string]any{"durablebrowsers": map[string]any{
			"url": url, "headers": map[string]string{"Authorization": "Bearer " + envKey},
		}}}, indent, "  ")
		return indent + string(b)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Claude Code, every folder (the key stays in a file, never in an argument):\n\n  claude mcp add --scope user durablebrowsers --env %s=%s -- durablebrowsers mcp --client %s\n\n", keyFileEnv, file, client)
	fmt.Fprintf(&b, "A client that cannot run a program, over HTTP (run in the project; Windows cmd does not expand $PWD):\n\n  claude mcp add --transport http durablebrowsers %s --header \"Authorization: Bearer %s\" --header \"Durable-Project: $PWD\"\n\n", url, bearer)
	fmt.Fprintf(&b, ".mcp.json (Claude Code, Cursor's .cursor/mcp.json):\n\n%s\n", mcpJSON("  "))
	return b.String()
}

// shellWord quotes a path for a command line when it holds a space.
func shellWord(s string) string {
	if strings.ContainsAny(s, " \t") {
		return `"` + s + `"`
	}
	return s
}

// It makes no key itself: a secret is shown once, by the call that made it, and a daemon's log is not
// that call.
func firstStart(base, data string, madeWorkspace bool) string {
	var b strings.Builder
	b.WriteString("\nFirst start")
	if madeWorkspace {
		b.WriteString(": the workspace \"default\" is made")
	}
	fmt.Fprintf(&b, " in %s.\n\n  1. Make a key:   durablebrowsers key create --name claude --key-file <file>\n", data)
	b.WriteString("                   (it writes the key to the file, and prints the lines to paste for each client)\n")
	fmt.Fprintf(&b, "  2. Paste the first one into Claude Code, for every folder:\n\n     claude mcp add --scope user durablebrowsers --env %s=<file> -- durablebrowsers mcp --client claude-code\n\n", keyFileEnv)
	b.WriteString("  3. Check it:     durablebrowsers doctor\n\nThe page: durablebrowsers open\n\n")
	return b.String()
}
