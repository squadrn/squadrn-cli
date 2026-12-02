//go:build windows

package agy

import "path/filepath"

// hookExe is squadrn.exe, relative to the marketplace dir (as the Claude Windows hooks start it).
// agy runs a hook command through cmd /c, as Codex does, so the quoted path survives; the sh shim
// cannot run there.
const hookExe = `bin\squadrn.exe`

// shell is the shell agy runs the agent's commands in (run_command): PowerShell, as Antigravity
// does on Windows (not verified with agy itself, ADR 0016).
const shell = "powershell"

// hookCommand is the hooks.json command running squadrn's hook args from marketplace.
func hookCommand(marketplace, args string) string {
	return `"` + filepath.Join(marketplace, hookExe) + `" hook ` + args
}
