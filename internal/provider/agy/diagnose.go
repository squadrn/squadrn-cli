package agy

import (
	"context"

	"github.com/squadrn/squadrn-cli/internal/provider"
)

// Diagnose: nothing to check beyond the version.
func (CLI) Diagnose(context.Context) []provider.Notice { return nil }

// AccountNotices: another account runs with its own HOME, which the commands the agent runs see
// too; on Linux and Windows its login may go to an OS keyring every account shares (ADR 0016).
// A hooks.json agy cannot parse turns off the push guard with every other hook in it.
func (c CLI) AccountNotices(configDir string) []provider.Notice {
	var out []provider.Notice
	if p := c.hooksProblem(configDir); p != "" {
		out = append(out, provider.Notice{Warn: true, Text: p, Fix: "fix or remove " + c.hooksPath(configDir)})
	}
	if configDir == "" {
		return out
	}
	out = append(out, provider.Notice{
		Text: "runs with HOME set to the account dir: squadrn points git, gh, XDG, npm, Cargo, rustup and Go back at your home; other tools (shell rc files, ~/.netrc, cloud CLIs) see the account's",
	})
	if sharedKeyring {
		out = append(out, provider.Notice{
			Warn: true,
			Text: "agy may keep this account's login in the OS keyring, which every agy account on this machine shares: they may share one login",
			Fix:  "after each login, check that " + c.token(configDir) + " exists",
		})
	}
	return out
}
