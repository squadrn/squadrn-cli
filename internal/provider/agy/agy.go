// Package agy wraps Google's Antigravity CLI. It is the only package that knows agy's
// environment and on-disk conventions (no config-dir variable: an account is a HOME, with the
// state in <home>/.gemini; the token file antigravity-cli/antigravity-oauth-token), ADR 0016.
package agy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/squadrn/squadrn-cli/internal/fsx"
	"github.com/squadrn/squadrn-cli/internal/proc"
	"github.com/squadrn/squadrn-cli/internal/provider"
)

// CLI runs the installed agy.
type CLI struct {
	Bin string
	// Home is the user's home dir: the main account, whose state is Home/.gemini.
	Home string
	// ExtraEnv is appended to every invocation (the git-level guard's GIT_CONFIG_* entries).
	ExtraEnv []string
}

// Find locates agy on PATH (platform: lookPath).
func Find() (CLI, error) {
	bin, err := lookPath()
	if err != nil {
		return CLI{}, err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return CLI{}, err
	}
	return CLI{Bin: bin, Home: home}, nil
}

var errNotInstalled = errors.New("agy is not installed or not on PATH (" + provider.Antigravity.InstallHint + ")")

// state is the CLI's state dir for configDir (the account's HOME; "" is the main account).
func (c CLI) state(configDir string) string {
	if configDir == "" {
		return filepath.Join(c.Home, provider.Antigravity.MainState)
	}
	return filepath.Join(configDir, provider.Antigravity.StateDir)
}

// token is the account's token file, where agy keeps the login when it cannot use the OS
// keyring (a HOME without a default keychain on macOS).
func (c CLI) token(configDir string) string {
	return filepath.Join(c.state(configDir), provider.Antigravity.Credentials[0])
}

// env is environ for configDir with ExtraEnv applied; ExtraEnv entries replace inherited ones,
// because syscall.Exec, unlike os/exec, does not drop duplicate keys. The main account runs with
// the environment unchanged; another account runs with its dir as the home (homeVars) and the
// user's own configuration restored for the commands the agent runs (restoreEnv).
func (c CLI) env(configDir string) []string {
	var set []string
	if configDir != "" {
		for _, k := range homeVars {
			set = append(set, k+"="+configDir)
		}
		set = append(set, restoreEnv(c.Home, os.LookupEnv)...)
	}
	set = append(set, c.ExtraEnv...)
	drop := map[string]bool{}
	for _, kv := range set {
		k, _, _ := strings.Cut(kv, "=")
		drop[envKey(k)] = true
	}
	environ := os.Environ()
	out := make([]string, 0, len(environ)+len(set))
	for _, kv := range environ {
		if k, _, _ := strings.Cut(kv, "="); !drop[envKey(k)] {
			out = append(out, kv)
		}
	}
	return append(out, set...)
}

// restoreEnv points the tools an agent's commands use back at the user's home, which another
// account's HOME hides (ADR 0016 §2): each variable only when it is unset (or empty) and its
// target exists. ssh needs nothing: it takes the home from the password database.
func restoreEnv(home string, lookup func(string) (string, bool)) []string {
	unset := func(k string) bool {
		v, ok := lookup(k)
		return !ok || v == ""
	}
	var out []string
	add := func(k, path string) {
		if _, err := os.Stat(path); unset(k) && err == nil {
			out = append(out, k+"="+path)
		}
	}
	xdg := filepath.Join(home, ".config")
	if !unset("XDG_CONFIG_HOME") {
		xdg, _ = lookup("XDG_CONFIG_HOME")
	}
	if unset("GIT_CONFIG_GLOBAL") {
		for _, p := range []string{filepath.Join(home, ".gitconfig"), filepath.Join(xdg, "git", "config")} {
			if fsx.IsFile(p) {
				out = append(out, "GIT_CONFIG_GLOBAL="+p)
				break
			}
		}
	}
	add("GH_CONFIG_DIR", filepath.Join(xdg, "gh"))
	add("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	if unset("npm_config_userconfig") {
		add("NPM_CONFIG_USERCONFIG", filepath.Join(home, ".npmrc"))
	}
	add("CARGO_HOME", filepath.Join(home, ".cargo"))
	add("RUSTUP_HOME", filepath.Join(home, ".rustup"))
	add("GOPATH", filepath.Join(home, "go"))
	return out
}

func (c CLI) Output(ctx context.Context, configDir string, args ...string) ([]byte, error) {
	out, err := proc.Output(ctx, proc.Options{Env: c.env(configDir)}, c.Bin, args...)
	if err != nil {
		return out, fmt.Errorf("agy %s: %w", strings.Join(args, " "), err)
	}
	return out, nil
}

// Run runs an interactive agy as a child and returns when it ends (platform: runChild); a
// non-zero exit is an ExitStatus. After a login of another account it records where the login
// went (CheckCredentials).
func (c CLI) Run(configDir string, args []string) error {
	err := runChild(c.Bin, c.argv(args), c.env(configDir))
	if err == nil && configDir != "" && slices.Equal(args, c.LoginArgs()) {
		err = c.recordLogin(configDir)
	}
	if err != nil {
		var es provider.ExitStatus
		if errors.As(err, &es) {
			return es
		}
		return fmt.Errorf("run %s: %w", c.Bin, err)
	}
	return nil
}

// Exec runs an interactive agy session in place of squadrn (platform: run).
func (c CLI) Exec(configDir string, args []string) error {
	if err := run(c.Bin, c.argv(args), c.env(configDir)); err != nil {
		var es provider.ExitStatus
		if errors.As(err, &es) {
			return es
		}
		return fmt.Errorf("exec %s: %w", c.Bin, err)
	}
	return nil
}

func (CLI) argv(args []string) []string {
	return append([]string{provider.Antigravity.Binary}, args...)
}

// LoginArgs: agy has no login command. `-p /usage` costs no model request; without a login it
// runs the OAuth flow first (the code is pasted into the terminal), prints the quota and exits.
// Never --disable-slash-commands, which would send /usage to the model as a prompt.
func (CLI) LoginArgs() []string { return []string{"-p", "/usage", "--output-format", "text"} }

// LogoutArgs: none; another account's login is its token file (LogoutFiles), main's is logged
// out in agy itself (LogoutHint).
func (CLI) LogoutArgs() []string { return nil }

// LogoutFiles are the token file of another account; main's login is in the OS keyring.
func (c CLI) LogoutFiles(configDir string) []string {
	if configDir == "" {
		return nil
	}
	return []string{c.token(configDir)}
}

// LogoutHint: agy refuses /logout in print mode, so the main account is logged out in a session.
func (CLI) LogoutHint(configDir string) string {
	if configDir != "" {
		return ""
	}
	return "agy cannot log out from the command line: run agy, then /logout"
}
