package agy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/squadrn/squadrn-cli/internal/fsx"
	"github.com/squadrn/squadrn-cli/internal/provider"
)

// Layer 1 of the push guard is the named hook "squadrn" in the account's
// .gemini/config/hooks.json (ADR 0016 §5): an object of named hooks, so squadrn owns one key and
// keeps the user's others. agy ignores a file it cannot parse as a whole, silently, so squadrn
// never writes over one and doctor reports it.

const (
	hookName     = "squadrn"
	guardMatcher = "^(run_command|manage_task)$"
	guardArgs    = "guard-git --agent agy"
	hookTimeout  = 5 // seconds
	// parseError is what agy logs when it ignores hooks.json.
	parseError = "Failed to parse hooks file"
)

// The events of a named hook: tool events take {matcher, hooks} groups, the others a flat list
// of handlers.
var (
	toolEvents = map[string]bool{"PreToolUse": true, "PostToolUse": true}
	flatEvents = map[string]bool{"SessionStart": true, "PreInvocation": true, "PostInvocation": true, "Stop": true}
)

func (c CLI) hooksPath(configDir string) string {
	return filepath.Join(c.state(configDir), "config", "hooks.json")
}

// entry is squadrn's named hook for marketplace.
func entry(marketplace string) json.RawMessage {
	b, _ := json.Marshal(map[string]any{"PreToolUse": []any{map[string]any{
		"matcher": guardMatcher,
		"hooks":   []any{map[string]any{"type": "command", "command": hookCommand(marketplace, guardArgs), "timeout": hookTimeout}},
	}}})
	return b
}

// readHooks reads hooks.json at path; a missing file is empty, one that is not a JSON object is
// an error.
func readHooks(path string) (map[string]json.RawMessage, []byte, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]json.RawMessage{}, nil, nil
	} else if err != nil {
		return nil, nil, err
	}
	doc := map[string]json.RawMessage{}
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, b, fmt.Errorf("%s is not a JSON object agy can read (%w): agy ignores every hook in it", path, err)
	}
	if doc == nil {
		doc = map[string]json.RawMessage{}
	}
	return doc, b, nil
}

// validate checks every named hook against the shape agy parses: an unexpected shape anywhere
// turns off the whole file. Unknown keys are left to agy.
func validate(doc map[string]json.RawMessage) error {
	for name, raw := range doc {
		var hook map[string]json.RawMessage
		if json.Unmarshal(raw, &hook) != nil || hook == nil {
			return fmt.Errorf("hook %q is not an object", name)
		}
		for key, v := range hook {
			var err error
			switch {
			case key == "enabled":
				var b bool
				err = json.Unmarshal(v, &b)
			case toolEvents[key]:
				var groups []struct {
					Matcher *string          `json:"matcher"`
					Hooks   []map[string]any `json:"hooks"`
				}
				if err = json.Unmarshal(v, &groups); err == nil {
					for _, g := range groups {
						if g.Hooks == nil {
							err = errors.New("a group without hooks")
						} else {
							err = handlers(g.Hooks)
						}
						if err != nil {
							break
						}
					}
				}
			case flatEvents[key]:
				var list []map[string]any
				if err = json.Unmarshal(v, &list); err == nil {
					err = handlers(list)
				}
			}
			if err != nil {
				return fmt.Errorf("hook %q, %s: %w", name, key, err)
			}
		}
	}
	return nil
}

// handlers checks a list of handlers: each runs a command.
func handlers(list []map[string]any) error {
	for _, h := range list {
		if cmd, ok := h["command"].(string); !ok || cmd == "" {
			return errors.New("a handler without a command")
		}
	}
	return nil
}

// setHooks makes squadrn's named hook in hooks.json at path that of marketplace ("" removes it),
// keeping every other. It refuses a file it cannot parse and reports whether the file changed.
func setHooks(path, marketplace string) (bool, error) {
	doc, raw, err := readHooks(path)
	if err != nil {
		return false, fmt.Errorf("%w; fix or remove it", err)
	}
	if marketplace == "" {
		delete(doc, hookName)
	} else {
		doc[hookName] = entry(marketplace)
		if err := validate(map[string]json.RawMessage{hookName: doc[hookName]}); err != nil {
			return false, err
		}
	}
	if raw == nil && len(doc) == 0 {
		return false, nil
	}
	b, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return false, err
	}
	b = append(b, '\n')
	if raw != nil && compact(raw) == compact(b) {
		return false, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	return true, fsx.WriteBytes(path, b, 0o600)
}

func compact(b []byte) string {
	var buf bytes.Buffer
	if json.Compact(&buf, b) != nil {
		return string(b)
	}
	return buf.String()
}

// InstallPlugin writes squadrn's named hook from marketplace into the account's hooks.json. It
// reports whether it changed anything.
func (c CLI) InstallPlugin(_ context.Context, configDir, marketplace string) (bool, error) {
	return setHooks(c.hooksPath(configDir), marketplace)
}

// UpdatePlugin has nothing to do: agy runs the hooks in hooks.json without a trust step, and
// InstallPlugin already rewrote a changed command.
func (CLI) UpdatePlugin(context.Context, string) error { return nil }

// RemovePlugin removes squadrn's named hook; other hooks are kept.
func (c CLI) RemovePlugin(_ context.Context, configDir string) error {
	path := c.hooksPath(configDir)
	if !fsx.IsFile(path) {
		return nil
	}
	_, err := setHooks(path, "")
	return err
}

// EnablePluginArgs is empty: account repair rewrites the hook.
func (CLI) EnablePluginArgs() []string { return nil }

// PluginState: installed is squadrn's named hook in hooks.json (or a file agy cannot read, which
// may hold it); enabled that agy runs it as squadrn wrote it, from a file agy can parse.
func (c CLI) PluginState(_ context.Context, configDir string) (installed, enabled bool, err error) {
	doc, raw, rerr := readHooks(c.hooksPath(configDir))
	if rerr != nil {
		// A file agy cannot read may hold the hook; doctor names the problem (AccountNotices).
		return raw != nil, false, nil //nolint:nilerr
	}
	h, ok := doc[hookName]
	if !ok {
		return false, false, nil
	}
	return true, ours(h) && c.hooksProblem(configDir) == "", nil
}

// hooksProblem says why agy ignores the account's hooks.json, squadrn's hook with every other:
// it does not parse, a named hook has a shape agy rejects, or agy logged a parse error since the
// file last changed. "" when there is none or no file.
func (c CLI) hooksProblem(configDir string) string {
	path := c.hooksPath(configDir)
	doc, raw, err := readHooks(path)
	switch {
	case err != nil:
		return err.Error()
	case raw == nil:
		return ""
	}
	if err := validate(doc); err != nil {
		return path + ": " + err.Error() + ", so agy ignores every hook in it"
	}
	if logged := c.loggedParseError(configDir, path); logged != "" {
		return "agy could not parse " + path + " and ignores every hook in it (" + logged + ")"
	}
	return ""
}

// ours reports whether squadrn's named hook is enabled and runs the guard on the command tools
// from an entry point that exists.
func ours(raw json.RawMessage) bool {
	var h struct {
		Enabled    *bool `json:"enabled"`
		PreToolUse []struct {
			Matcher string `json:"matcher"`
			Hooks   []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"PreToolUse"`
	}
	if json.Unmarshal(raw, &h) != nil || h.Enabled != nil && !*h.Enabled {
		return false
	}
	for _, g := range h.PreToolUse {
		if g.Matcher != guardMatcher {
			continue
		}
		for _, x := range g.Hooks {
			if provider.SquadrnCommand(x.Command) && strings.HasSuffix(x.Command, guardArgs) && entryExists(x.Command) {
				return true
			}
		}
	}
	return false
}

// entryExists reports whether the quoted program a hook command starts is there.
func entryExists(cmd string) bool {
	_, rest, ok := strings.Cut(cmd, `"`)
	if !ok {
		return false
	}
	p, _, ok := strings.Cut(rest, `"`)
	return ok && fsx.IsFile(p)
}

// logTail is how much of agy's newest log is searched.
const logTail = 4 << 20

// loggedParseError is the name of agy's newest log when it says hooks.json could not be parsed
// and is not older than hooks.json (a fixed file is not reported until agy logs again).
func (c CLI) loggedParseError(configDir, hooks string) string {
	hi, err := os.Stat(hooks)
	if err != nil {
		return ""
	}
	logs, _ := filepath.Glob(filepath.Join(c.state(configDir), "antigravity-cli", "log", "cli-*.log"))
	var newest string
	var at time.Time
	for _, l := range logs {
		if fi, err := os.Stat(l); err == nil && fi.Mode().IsRegular() && fi.ModTime().After(at) {
			newest, at = l, fi.ModTime()
		}
	}
	if newest == "" || at.Before(hi.ModTime()) {
		return ""
	}
	f, err := os.Open(newest)
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	if fi, err := f.Stat(); err == nil && fi.Size() > logTail {
		_, _ = f.Seek(fi.Size()-logTail, 0)
	}
	b := make([]byte, logTail)
	n, _ := io.ReadFull(f, b)
	if !bytes.Contains(b[:n], []byte(parseError)) {
		return ""
	}
	return "see " + newest
}
