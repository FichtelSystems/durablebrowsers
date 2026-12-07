//go:build windows

package main

import (
	"os/exec"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

const httpAssociation = `Software\Microsoft\Windows\Shell\Associations\UrlAssociations\http\`

// Newer Windows keeps the choice under UserChoiceLatest\ProgId and may leave an older one under
// UserChoice, so that one is read only when the first is not there.
func webProgram(target string) (*exec.Cmd, string) {
	progID := ""
	for _, key := range []string{httpAssociation + `UserChoiceLatest\ProgId`, httpAssociation + `UserChoice`} {
		if progID = stringValue(registry.CURRENT_USER, key, "ProgId"); progID != "" {
			break
		}
	}
	if progID == "" {
		return nil, ""
	}
	template := stringValue(registry.CLASSES_ROOT, progID+`\shell\open\command`, "")
	if template == "" {
		return nil, ""
	}
	program, cmdline, err := windowsCommand(template, target)
	if err != nil {
		return nil, ""
	}
	cmd := exec.Command(program)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: cmdline}
	return cmd, ""
}

func stringValue(root registry.Key, path, name string) string {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return ""
	}
	defer k.Close()
	v, kind, err := k.GetStringValue(name)
	if err != nil {
		return ""
	}
	if kind == registry.EXPAND_SZ {
		if expanded, err := registry.ExpandString(v); err == nil {
			v = expanded
		}
	}
	return v
}
