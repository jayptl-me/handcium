package core

import (
	"fmt"
	"strings"
)

// Slash commands: handled before the brain. A local command never costs a
// model call; an unknown one passes through to the brain exactly as typed.

type commandInput struct {
	Type string `json:"type"`
	Hint string `json:"hint"`
}

// Command is one advertised slash command (available_commands_update form).
type Command struct {
	Name        string       `json:"name"`
	Description string       `json:"description"`
	Input       commandInput `json:"input"`
}

// CommandsList is the seven commands, in menu order.
var CommandsList = []Command{
	{Name: "plan", Description: "Think it through and return a plan, changing nothing", Input: commandInput{Type: "text", Hint: "what to plan"}},
	{Name: "build", Description: "Switch this session to Build: read, write and run", Input: commandInput{Type: "text", Hint: ""}},
	{Name: "read", Description: "Switch this session to Read only: nothing written or run", Input: commandInput{Type: "text", Hint: ""}},
	{Name: "goal", Description: "Set or show this thread's standing goal", Input: commandInput{Type: "text", Hint: "the goal, or clear"}},
	{Name: "compact", Description: "Summarise this chat into a new one, so a long thread stays usable", Input: commandInput{Type: "text", Hint: ""}},
	{Name: "status", Description: "What the harness is doing right now, without asking the model", Input: commandInput{Type: "text", Hint: ""}},
	{Name: "help", Description: "List the commands", Input: commandInput{Type: "text", Hint: ""}},
}

// PlanPrefix rewrites /plan into an instruction to plan and not build.
const PlanPrefix = "Produce a plan and change nothing. Do not write files, do not run commands, do not " +
	"start work. Read whatever you need first, then answer with the plan: the steps, the " +
	"files each step touches, and what would make you stop. End by asking for a go-ahead.\n\n" +
	"The task to plan:\n"

// Available returns a copy of the command list.
func Available() []Command {
	out := make([]Command, len(CommandsList))
	copy(out, CommandsList)
	return out
}

// Parse splits "/plan do x" into ("/plan", "do x"). ok=false: not a command.
func Parse(text string) (string, string, bool) {
	stripped := strings.TrimLeft(text, " \t\n\r\v\f")
	if !strings.HasPrefix(stripped, "/") {
		return "", "", false
	}
	head, rest, _ := strings.Cut(stripped[1:], " ")
	name := strings.ToLower(strings.TrimSpace(head))
	if name == "" {
		return "", "", false
	}
	return "/" + name, strings.TrimSpace(rest), true
}

// HandleOptions carries the callbacks a local command may need. Mode is
// accepted for parity with Python; handling keys off the command itself.
type HandleOptions struct {
	Mode       string
	SwitchMode func(mode string)
	StatusText func() string
	GoalText   string
	SetGoal    func(goal string)
}

// HandleResult is a handled command's outcome: Reply (final for the turn),
// Prompt (rewritten text for the brain), or Action "compact".
type HandleResult struct {
	Reply   string
	Prompt  string
	Action  string
	Handled string
}

// HandleSlash returns nil to pass text through unchanged.
func HandleSlash(text string, opts HandleOptions) *HandleResult {
	name, rest, ok := Parse(text)
	if !ok {
		return nil
	}
	switch name {
	case "/help":
		lines := []string{"", "The commands this session understands:", ""}
		for _, command := range CommandsList {
			hint := ""
			if command.Input.Hint != "" {
				hint = "  — " + command.Input.Hint
			}
			lines = append(lines, fmt.Sprintf("  %-8s %s%s", "/"+command.Name, command.Description, hint))
		}
		lines = append(lines, "", "Anything else beginning with / is sent to the chat as typed.", "")
		return &HandleResult{Reply: strings.Join(lines, "\n"), Handled: name}
	case "/read", "/build":
		want := name[1:]
		if rest != "" {
			return &HandleResult{
				Reply:   fmt.Sprintf("_(%s takes no arguments, so '%s' was ignored)_", name, rest),
				Handled: name}
		}
		if opts.SwitchMode != nil {
			opts.SwitchMode(want)
		}
		if want == "read" {
			return &HandleResult{
				Reply:   "_(this session is now **Read only**: nothing will be written or run until you switch it back, in the picker or with /build)_",
				Handled: name}
		}
		return &HandleResult{
			Reply:   "_(this session is now **Build**: writes and commands are available again, and each one still asks first)_",
			Handled: name}
	case "/goal":
		if rest == "" {
			if opts.GoalText != "" {
				return &HandleResult{Reply: fmt.Sprintf("_(standing goal: **%s**)_", opts.GoalText), Handled: name}
			}
			return &HandleResult{
				Reply:   "_(no standing goal in this thread. `/goal <what you want>` sets one; it is repeated to the chat on every turn)_",
				Handled: name}
		}
		if strings.EqualFold(rest, "clear") {
			if opts.GoalText == "" {
				return &HandleResult{Reply: "_(there was no goal to clear)_", Handled: name}
			}
			if opts.SetGoal != nil {
				opts.SetGoal("")
			}
			return &HandleResult{Reply: "_(goal cleared)_", Handled: name}
		}
		if opts.SetGoal != nil {
			opts.SetGoal(rest)
		}
		return &HandleResult{
			Reply:   fmt.Sprintf("_(standing goal set: **%s**. It rides along with every turn until you `/goal clear` it.)_", rest),
			Handled: name}
	case "/status":
		reply := ""
		if opts.StatusText != nil {
			reply = opts.StatusText()
		}
		if opts.GoalText != "" && strings.HasSuffix(reply, ")_") {
			reply = reply[:len(reply)-2] + " · goal: " + opts.GoalText + ")_"
		}
		return &HandleResult{Reply: reply, Handled: name}
	case "/compact":
		if rest != "" {
			return &HandleResult{Reply: "_(/compact takes no arguments)_", Handled: name}
		}
		return &HandleResult{Action: "compact", Handled: name}
	case "/plan":
		if rest == "" {
			return &HandleResult{Reply: "_(tell me what to plan: `/plan <the task>`)_", Handled: name}
		}
		return &HandleResult{Prompt: PlanPrefix + rest, Handled: name}
	}
	return nil
}
