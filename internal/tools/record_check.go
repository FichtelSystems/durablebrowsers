package tools

import (
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
)

// What a replay file may bring in, checked with the rules the recording itself keeps: a file is untrusted
// data, and a step it holds must be one that recording could have written.

func ReplayTool(tool string) bool {
	return slices.Contains(steps, tool) || slices.Contains([]string{"browser_open", "browser_tabs", "browser_animation", "browser_viewport"}, tool)
}

func StepAddress(raw string) string { return stepAddress(raw) }

func CheckStepAddress(u string) bool {
	if prefix, ok := strings.CutSuffix(u, "#"+masked); ok {
		u = prefix
	}
	return stepAddress(u) == u
}

var argKey = regexp.MustCompile(`(?:^| )([A-Za-z][A-Za-z0-9_]{0,30})=`)

var (
	maskedCount = regexp.MustCompile("^" + masked + `\([0-9]{1,4}\)$`)
	digits      = regexp.MustCompile(`^[0-9]{1,6}$`)
	// An origin as the log keeps it (origin): a lower-case scheme, whichever the page had (chrome://settings,
	// about is none), and a host.
	plainOrigin = regexp.MustCompile(`^[a-z][a-z0-9+.-]{0,31}://[^/?#@\s\x00-\x1f]{1,253}$`)
)

const maxStepArgs = 2000

// CheckStepArgs says whether a step's arguments are in the form recording keeps them: `name=value` words in
// which a value is masked, a boolean, a count, an origin without path, query or login, a ref, a mode or a
// name of the shapes the log shows (`shown`), a secret's name, or a named key for browser_press.
func CheckStepArgs(tool, args string) bool {
	if args == "" {
		return true
	}
	if len(args) > maxStepArgs || !utf8.ValidString(args) || strings.ContainsAny(args, "\n\r\x00") {
		return false
	}
	at := argKey.FindAllStringSubmatchIndex(args, -1)
	if len(at) == 0 || at[0][0] != 0 {
		return false
	}
	for i, m := range at {
		end := len(args)
		if i+1 < len(at) {
			end = at[i+1][0]
		}
		key, value := args[m[2]:m[3]], args[m[1]:end]
		if !argValue(tool, key, value) {
			return false
		}
	}
	return true
}

func argValue(tool, key, value string) bool {
	switch {
	case value == "":
		return false
	case value == masked || value == "true" || value == "false":
		return true
	case maskedCount.MatchString(value):
		return true
	case key == "url":
		return value == "?" || plainOrigin.MatchString(value)
	case key == "devices":
		return digits.MatchString(value)
	case key == "secret":
		return secrets.ValidName(value)
	case key == "key" && tool == "browser_press":
		return namedKey.MatchString(value)
	}
	re, listed := shown[key]
	return listed && re.MatchString(strings.TrimSuffix(value, "…"))
}

const HeldWhy = heldWhy
