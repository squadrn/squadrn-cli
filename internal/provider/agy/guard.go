package agy

import (
	"encoding/json"
	"errors"
	"strings"

	"github.com/squadrn/squadrn-cli/internal/provider"
)

// Guard reads agy's PreToolUse payload and replies in its form (ADR 0016 §5).
type Guard struct{}

// The tools that run commands: run_command, and manage_task, whose send_input writes to a
// running command's stdin.
const (
	runTool    = "run_command"
	taskTool   = "manage_task"
	sendAction = "send_input"
)

// ParseTool reads toolCall.args.CommandLine of run_command and toolCall.args.Input of
// manage_task's send_input, in cwd. Input goes to a command that is already running, maybe a
// shell the agent started, so its lines are judged as commands. Other manage_task actions start
// nothing new and are judged as an empty command; any other tool has no Shell. A payload without
// the tool or the text it runs is an error, so a renamed field never lets a command through.
func (Guard) ParseTool(raw []byte) (provider.ToolCall, error) {
	var in struct {
		Cwd      string `json:"cwd"`
		ToolCall *struct {
			Name string `json:"name"`
			Args struct {
				CommandLine *string `json:"CommandLine"`
				Action      string  `json:"Action"`
				Input       *string `json:"Input"`
			} `json:"args"`
		} `json:"toolCall"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return provider.ToolCall{}, err
	}
	if in.ToolCall == nil || in.ToolCall.Name == "" {
		return provider.ToolCall{}, errors.New("no toolCall.name")
	}
	tc := in.ToolCall
	call := provider.ToolCall{Dir: in.Cwd, Tool: tc.Name}
	switch tc.Name {
	case runTool:
		if tc.Args.CommandLine == nil || strings.TrimSpace(*tc.Args.CommandLine) == "" {
			return provider.ToolCall{}, errors.New("run_command without CommandLine")
		}
		call.Command, call.Shell = *tc.Args.CommandLine, shell
	case taskTool:
		call.Shell = shell
		if tc.Args.Action == "" {
			return provider.ToolCall{}, errors.New("manage_task without Action")
		}
		if tc.Args.Action == sendAction {
			if tc.Args.Input == nil {
				return provider.ToolCall{}, errors.New("send_input without Input")
			}
			call.Command, call.Input = *tc.Args.Input, true
		}
	}
	return call, nil
}

// reply is agy's PreToolUse decision.
func reply(decision, reason string) string {
	b, _ := json.Marshal(struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}{decision, reason})
	return string(b) + "\n"
}

// Block denies the call; agy tells the agent "tool call denied by pre-tool hook: <reason>".
func (Guard) Block(reason string) (stdout, stderr string, code int) {
	return reply("deny", reason), "", 0
}

// Ask is force_ask: unlike ask, a cached "always allow" does not waive it.
func (Guard) Ask(reason string) (stdout, stderr string, code int) {
	return reply("force_ask", reason), "", 0
}

// Fail denies the call and exits 2: agy blocks on a non-zero exit even if it could not read the
// reply.
func (Guard) Fail(reason string) (stdout, stderr string, code int) {
	return reply("deny", reason), reason + "\n", 2
}
