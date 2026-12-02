package agy

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/squadrn/squadrn-cli/internal/provider"
)

func writeText(t *testing.T, path, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
		t.Fatal(err)
	}
}

func marketplace(t *testing.T) string {
	t.Helper()
	mp := t.TempDir()
	writeText(t, filepath.Join(mp, "plugin", "bin", "squadrn-hook"), "#!/bin/sh\n")
	writeText(t, filepath.Join(mp, "bin", "squadrn.exe"), "")
	return mp
}

func TestParseTool(t *testing.T) {
	for _, tc := range []struct {
		name, in string
		want     provider.ToolCall
		err      bool
	}{
		{
			"run", `{"cwd":"/r","toolCall":{"name":"run_command","args":{"CommandLine":"git push","WaitMsBeforeAsync":0}}}`,
			provider.ToolCall{Command: "git push", Dir: "/r", Shell: shell, Tool: "run_command"},
			false,
		},
		{
			"send", `{"cwd":"/r","toolCall":{"name":"manage_task","args":{"Action":"send_input","Input":"cd x\ngit push\n","TaskId":"t"}}}`,
			provider.ToolCall{Command: "cd x\ngit push\n", Dir: "/r", Shell: shell, Tool: "manage_task", Input: true},
			false,
		},
		{
			"empty input", `{"cwd":"/r","toolCall":{"name":"manage_task","args":{"Action":"send_input","Input":""}}}`,
			provider.ToolCall{Dir: "/r", Shell: shell, Tool: "manage_task", Input: true},
			false,
		},
		{
			"other action", `{"cwd":"/r","toolCall":{"name":"manage_task","args":{"Action":"kill","TaskId":"t"}}}`,
			provider.ToolCall{Dir: "/r", Shell: shell, Tool: "manage_task"},
			false,
		},
		{
			"other tool", `{"cwd":"/r","toolCall":{"name":"read_file","args":{"Path":"x"}}}`,
			provider.ToolCall{Dir: "/r", Tool: "read_file"},
			false,
		},
		{"no CommandLine", `{"toolCall":{"name":"run_command","args":{"Command":"git push"}}}`, provider.ToolCall{}, true},
		{"blank CommandLine", `{"toolCall":{"name":"run_command","args":{"CommandLine":" "}}}`, provider.ToolCall{}, true},
		{"no Input", `{"toolCall":{"name":"manage_task","args":{"Action":"send_input","Text":"git push"}}}`, provider.ToolCall{}, true},
		{"no Action", `{"toolCall":{"name":"manage_task","args":{"Input":"git push"}}}`, provider.ToolCall{}, true},
		{"no toolCall", `{"cwd":"/r","tool_name":"run_command"}`, provider.ToolCall{}, true},
		{"not JSON", `{"cwd":`, provider.ToolCall{}, true},
	} {
		got, err := Guard{}.ParseTool([]byte(tc.in))
		if (err != nil) != tc.err || got != tc.want {
			t.Errorf("%s: %+v, %v", tc.name, got, err)
		}
	}
}

func TestReplies(t *testing.T) {
	var r struct{ Decision, Reason string }
	for _, tc := range []struct {
		f        func(string) (string, string, int)
		decision string
		code     int
	}{{Guard{}.Block, "deny", 0}, {Guard{}.Ask, "force_ask", 0}, {Guard{}.Fail, "deny", 2}} {
		out, _, code := tc.f(`say "no"`)
		if err := json.Unmarshal([]byte(out), &r); err != nil || r.Decision != tc.decision || r.Reason != `say "no"` || code != tc.code {
			t.Errorf("%s: %q %d %v", tc.decision, out, code, err)
		}
	}
}

func TestGuardInstaller(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	c := CLI{Home: home}
	acct := filepath.Join(home, ".agy-work")
	path := filepath.Join(acct, ".gemini", "config", "hooks.json")
	mp := marketplace(t)

	if inst, en, err := c.PluginState(ctx, acct); inst || en || err != nil {
		t.Fatalf("no file: %v %v %v", inst, en, err)
	}
	if err := c.RemovePlugin(ctx, acct); err != nil {
		t.Fatal(err)
	}
	// The user's own named hooks stay; an old squadrn hook is replaced.
	writeText(t, path, `{"mine":{"Stop":[{"type":"command","command":"say done"}]},"squadrn":{"PreToolUse":[{"matcher":"run_command","hooks":[{"type":"command","command":"\"/old/plugin/bin/squadrn-hook\" guard-git --agent agy"}]}]}}`)
	if inst, en, _ := c.PluginState(ctx, acct); !inst || en {
		t.Fatalf("an old hook: %v %v", inst, en)
	}
	if changed, err := c.InstallPlugin(ctx, acct, mp); err != nil || !changed {
		t.Fatalf("install: %v %v", changed, err)
	}
	b, _ := os.ReadFile(path)
	if strings.Contains(string(b), "/old/") || !strings.Contains(string(b), `"say done"`) || !strings.Contains(string(b), `"matcher": "^(run_command|manage_task)$"`) || !strings.Contains(string(b), `"timeout": 5`) {
		t.Fatalf("hooks.json = %s", b)
	}
	if inst, en, err := c.PluginState(ctx, acct); !inst || !en || err != nil {
		t.Fatalf("installed: %v %v %v", inst, en, err)
	}
	if changed, err := c.InstallPlugin(ctx, acct, mp); err != nil || changed {
		t.Fatalf("again: %v %v", changed, err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}

	// Turned off, or another named hook agy rejects: not run.
	var doc map[string]json.RawMessage
	_ = json.Unmarshal(b, &doc)
	off := strings.Replace(string(b), `"squadrn": {`, `"squadrn": {"enabled": false,`, 1)
	writeText(t, path, off)
	if inst, en, _ := c.PluginState(ctx, acct); !inst || en {
		t.Fatalf("turned off: %v %v", inst, en)
	}
	writeText(t, path, `{"mine":{"Stop":[{"matcher":"x","hooks":[]}]},"squadrn":`+string(doc["squadrn"])+`}`)
	if inst, en, _ := c.PluginState(ctx, acct); !inst || en {
		t.Fatalf("bad neighbour: %v %v", inst, en)
	}
	if p := c.hooksProblem(acct); !strings.Contains(p, `hook "mine", Stop`) {
		t.Errorf("problem = %q", p)
	}

	// A file agy cannot parse is never written over, and doctor hears of it.
	writeText(t, path, `{"mine": `)
	if _, err := c.InstallPlugin(ctx, acct, mp); err == nil || !strings.Contains(err.Error(), "fix or remove it") {
		t.Fatalf("unparsable: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != `{"mine": ` {
		t.Fatalf("rewritten: %s", b)
	}
	if inst, en, err := c.PluginState(ctx, acct); !inst || en || err != nil {
		t.Fatalf("unparsable state: %v %v %v", inst, en, err)
	}
	if n := c.AccountNotices(acct); !n[0].Warn || !strings.Contains(n[0].Text, "agy ignores every hook") || !strings.Contains(n[0].Fix, path) {
		t.Errorf("notices = %+v", n)
	}

	// Removing keeps the others; removing the last leaves an empty object.
	writeText(t, path, `{"mine":{"Stop":[{"type":"command","command":"say done"}]}}`)
	if _, err := c.InstallPlugin(ctx, acct, mp); err != nil {
		t.Fatal(err)
	}
	if err := c.RemovePlugin(ctx, acct); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); strings.Contains(string(b), "squadrn") || !strings.Contains(string(b), "say done") {
		t.Fatalf("removed: %s", b)
	}
	if args := c.EnablePluginArgs(); args != nil || c.UpdatePlugin(ctx, acct) != nil {
		t.Fatal("enable/update")
	}
}

func TestLoggedParseError(t *testing.T) {
	ctx := context.Background()
	c := CLI{Home: t.TempDir()}
	if _, err := c.InstallPlugin(ctx, "", marketplace(t)); err != nil {
		t.Fatal(err)
	}
	hooks := c.hooksPath("")
	logs := filepath.Join(c.Home, ".gemini", "antigravity-cli", "log")
	writeText(t, filepath.Join(logs, "cli-1.log"), "Failed to parse hooks file x\n")
	writeText(t, filepath.Join(logs, "cli-2.log"), "ok\n")
	old := time.Now().Add(-time.Hour)
	_ = os.Chtimes(filepath.Join(logs, "cli-1.log"), old, old)
	if _, en, _ := c.PluginState(ctx, ""); !en {
		t.Fatal("an older log reported")
	}
	writeText(t, filepath.Join(logs, "cli-2.log"), "x\nFailed to parse hooks file "+hooks+"\n")
	if _, en, _ := c.PluginState(ctx, ""); en {
		t.Fatal("the newest log's parse error missed")
	}
	if n := c.AccountNotices(""); len(n) != 1 || !strings.Contains(n[0].Text, "cli-2.log") {
		t.Errorf("notices = %+v", n)
	}
	// A file changed after the log is not blamed until agy logs again.
	future := time.Now().Add(time.Hour)
	_ = os.Chtimes(hooks, future, future)
	if _, en, _ := c.PluginState(ctx, ""); !en {
		t.Fatal("a fixed file reported")
	}
}

func TestHookCommand(t *testing.T) {
	cmd := hookCommand(marketplace(t), guardArgs)
	if !provider.SquadrnCommand(cmd) || !entryExists(cmd) || !strings.HasSuffix(cmd, "guard-git --agent agy") {
		t.Fatalf("command = %s", cmd)
	}
	if entryExists("no quotes") || entryExists(`"open`) {
		t.Fatal("entryExists")
	}
	if !provider.Antigravity.Caps.Plugins || provider.Antigravity.NoGitHooks {
		t.Fatal("caps")
	}
	if err := validate(map[string]json.RawMessage{
		"a": json.RawMessage(`{"enabled":"yes"}`),
	}); err == nil {
		t.Error("enabled must be a bool")
	}
	for _, bad := range []string{`[]`, `{"PreToolUse":{}}`, `{"PreToolUse":[{"matcher":"x"}]}`, `{"Stop":[{"type":"command"}]}`} {
		if validate(map[string]json.RawMessage{"a": json.RawMessage(bad)}) == nil {
			t.Errorf("%s validated", bad)
		}
	}
	if err := validate(map[string]json.RawMessage{"a": json.RawMessage(`{"enabled":true,"Other":1,"SessionStart":[{"type":"command","command":"x"}]}`)}); err != nil {
		t.Error(err)
	}
}
