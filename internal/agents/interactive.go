package agents

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"

	"chisel/internal/core"
	"chisel/internal/models"
)

type InteractiveAgentConfig struct {
	AgentConfig      `yaml:",inline"`
	Mode             string   `json:"mode" yaml:"mode"`
	WhitelistActions []string `json:"whitelist_actions" yaml:"whitelist_actions"`
	ConfirmExit      bool     `json:"confirm_exit" yaml:"confirm_exit"`
}

func DefaultInteractiveAgentConfig() InteractiveAgentConfig {
	return InteractiveAgentConfig{
		AgentConfig: DefaultAgentConfig(),
		Mode:        "confirm",
		ConfirmExit: true,
	}
}

var modeCommands = map[string]string{
	"/u": "human",
	"/c": "confirm",
	"/y": "yolo",
}

// InteractiveAgent extends DefaultAgent with human-in-the-loop confirmation,
// yolo/confirm/human modes, action whitelisting, and slash commands.
type InteractiveAgent struct {
	*DefaultAgent
	InteractiveConfig InteractiveAgentConfig
	whitelistRegexps  []*regexp.Regexp
	reader            *bufio.Reader
	out               io.Writer
	isInteractive     bool
}

func NewInteractiveAgent(model core.Model, env core.Environment, cfg InteractiveAgentConfig) (*InteractiveAgent, error) {
	if cfg.Mode == "" {
		cfg.Mode = "confirm"
	}
	switch cfg.Mode {
	case "human", "confirm", "yolo":
	default:
		return nil, fmt.Errorf("invalid interactive mode %q (expected human, confirm, or yolo)", cfg.Mode)
	}

	compiled := make([]*regexp.Regexp, 0, len(cfg.WhitelistActions))
	for _, pat := range cfg.WhitelistActions {
		re, err := regexp.Compile(pat)
		if err != nil {
			return nil, fmt.Errorf("invalid whitelist_actions regex %q: %w", pat, err)
		}
		compiled = append(compiled, re)
	}

	base := NewDefaultAgent(model, env, cfg.AgentConfig)
	base.AgentType = "agents.InteractiveAgent"
	ia := &InteractiveAgent{
		DefaultAgent:      base,
		InteractiveConfig: cfg,
		whitelistRegexps:  compiled,
		reader:            bufio.NewReader(os.Stdin),
		out:               os.Stdout,
		isInteractive:     stdinIsTTY(),
	}
	base.OnAddMessages = ia.printMessages
	return ia, nil
}

func stdinIsTTY() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return false
	}
	return (info.Mode() & os.ModeCharDevice) != 0
}

func (a *InteractiveAgent) printMessages(msgs []core.Message) {
	for _, msg := range msgs {
		content := models.GetContentString(msg)
		if msg.Role == "assistant" {
			fmt.Fprintf(a.out, "\nchisel (step %d, $%.2f):\n", a.NCalls, a.Cost)
		} else {
			roleTitle := msg.Role
			if len(roleTitle) > 0 {
				roleTitle = strings.ToUpper(roleTitle[:1]) + roleTitle[1:]
			}
			fmt.Fprintf(a.out, "\n%s:\n", roleTitle)
		}
		fmt.Fprintln(a.out, content)
	}
}

func (a *InteractiveAgent) Run(task string, extraVars map[string]any) (map[string]any, error) {
	if err := a.InitRun(task, extraVars); err != nil {
		return nil, err
	}
	return a.RunLoop(a.Step)
}

func (a *InteractiveAgent) Step() error {
	fmt.Fprintln(a.out, strings.Repeat("-", 60))
	if a.OnStep != nil {
		a.OnStep(a.DefaultAgent)
	}

	sigCh := make(chan os.Signal, 1)
	if a.isInteractive {
		signal.Notify(sigCh, os.Interrupt)
		defer signal.Stop(sigCh)
	}

	msg, err := a.Query()
	if err == nil {
		_, err = a.ExecuteActions(msg)
	}

	select {
	case <-sigCh:
		signal.Stop(sigCh)
		prompt := "\n\nInterrupted. Type a comment/command (/h for available commands)\n> "
		interruptionMsg := strings.TrimSpace(a.promptAndHandleSlashCommands(prompt))
		if _, isModeCmd := modeCommands[interruptionMsg]; interruptionMsg == "" || isModeCmd {
			interruptionMsg = "Temporary interruption caught."
		}
		return core.NewUserInterruptionError(core.Message{
			Role:    "user",
			Content: fmt.Sprintf("Interrupted by user: %s", interruptionMsg),
			Extra:   map[string]any{"interrupt_type": "UserInterruption"},
		})
	default:
		return err
	}
}

func (a *InteractiveAgent) Query() (core.Message, error) {
	if a.InteractiveConfig.Mode == "human" {
		cmd := a.promptAndHandleSlashCommands("> ")
		if cmd != "/y" && cmd != "/c" {
			msg := core.Message{
				Role:    "user",
				Content: fmt.Sprintf("User command: \n```bash\n%s\n```", cmd),
				Extra: map[string]any{
					"actions": []core.Action{{Command: cmd}},
				},
			}
			a.AddMessages(msg)
			return msg, nil
		}
	}

	msg, err := a.DefaultAgent.Query()
	if err == nil {
		return msg, nil
	}

	var timeErr *core.TimeExceededError
	if errors.As(err, &timeErr) {
		return core.Message{}, err
	}

	var limErr *core.LimitsExceededError
	if errors.As(err, &limErr) {
		if !a.isInteractive {
			return core.Message{}, err
		}
		fmt.Fprintf(
			a.out,
			"Limits exceeded. Limits: %d steps, $%.2f.\nCurrent spend: %d steps, $%.2f.\n",
			a.DefaultAgent.Config.StepLimit,
			a.DefaultAgent.Config.CostLimit,
			a.NCalls,
			a.Cost,
		)
		fmt.Fprint(a.out, "New step limit: ")
		stepLine, _ := a.readLine()
		if v, convErr := strconv.Atoi(strings.TrimSpace(stepLine)); convErr == nil {
			a.DefaultAgent.Config.StepLimit = v
		}
		fmt.Fprint(a.out, "New cost limit: ")
		costLine, _ := a.readLine()
		if v, convErr := strconv.ParseFloat(strings.TrimSpace(costLine), 64); convErr == nil {
			a.DefaultAgent.Config.CostLimit = v
		}
		return a.DefaultAgent.Query()
	}
	return core.Message{}, err
}

func (a *InteractiveAgent) ExecuteActions(msg core.Message) ([]core.Message, error) {
	actions := extractActions(msg)
	commands := make([]string, len(actions))
	for i, act := range actions {
		commands[i] = act.Command
	}

	var outputs []core.ExecOutput
	var flowErr error

	if err := a.askConfirmationOrInterrupt(commands); err != nil {
		flowErr = err
	} else {
		for _, act := range actions {
			out, err := a.Env.Execute(act, "")
			if err != nil {
				var subErr *core.SubmittedError
				if errors.As(err, &subErr) {
					outputs = append(outputs, out)
					flowErr = a.checkForNewTaskOrSubmit(subErr)
					break
				}
				return nil, err
			}
			outputs = append(outputs, out)
		}
	}

	obsMsgs, fmtErr := a.Model.FormatObservationMessages(msg, outputs, a.GetTemplateVars(nil))
	if fmtErr != nil {
		return nil, fmtErr
	}
	added := a.AddMessages(obsMsgs...)
	if flowErr != nil {
		return added, flowErr
	}
	return added, nil
}

func (a *InteractiveAgent) shouldAskConfirmation(command string) bool {
	if a.InteractiveConfig.Mode != "confirm" {
		return false
	}
	for _, re := range a.whitelistRegexps {
		if re.MatchString(command) {
			return false
		}
	}
	return true
}

func (a *InteractiveAgent) askConfirmationOrInterrupt(commands []string) error {
	needsConfirm := false
	for _, c := range commands {
		if a.shouldAskConfirmation(c) {
			needsConfirm = true
			break
		}
	}
	if !needsConfirm {
		return nil
	}

	prompt := fmt.Sprintf(
		"Execute %d action(s)? [Enter to confirm, type comment to reject, or /h for commands]\n> ",
		len(commands),
	)
	input := strings.TrimSpace(a.promptAndHandleSlashCommands(prompt))
	switch input {
	case "", "/y":
		return nil
	case "/u":
		return core.NewUserInterruptionError(core.Message{
			Role:    "user",
			Content: "Commands not executed. Switching to human mode",
			Extra:   map[string]any{"interrupt_type": "UserRejection"},
		})
	default:
		return core.NewUserInterruptionError(core.Message{
			Role:    "user",
			Content: fmt.Sprintf("Commands not executed. The user rejected your commands with the following message: %s", input),
			Extra:   map[string]any{"interrupt_type": "UserRejection"},
		})
	}
}

func (a *InteractiveAgent) checkForNewTaskOrSubmit(subErr *core.SubmittedError) error {
	if !a.InteractiveConfig.ConfirmExit {
		return subErr
	}
	for {
		prompt := "Agent wants to finish. Type new task or Enter to quit (/h for commands)\n> "
		input := strings.TrimSpace(a.promptAndHandleSlashCommands(prompt))
		if input == "/u" {
			return core.NewUserInterruptionError(core.Message{
				Role:    "user",
				Content: "Switched to human mode.",
				Extra:   map[string]any{"interrupt_type": "UserInterruption"},
			})
		}
		if _, isModeCmd := modeCommands[input]; isModeCmd {
			continue
		}
		if input != "" {
			return core.NewUserInterruptionError(core.Message{
				Role:    "user",
				Content: fmt.Sprintf("The user added a new task: %s", input),
				Extra:   map[string]any{"interrupt_type": "UserNewTask"},
			})
		}
		return subErr
	}
}

func (a *InteractiveAgent) promptAndHandleSlashCommands(prompt string) string {
	for {
		fmt.Fprint(a.out, prompt)
		line, _ := a.readLine()
		if line == "/m" {
			return a.readMultiline()
		}
		if line == "/h" {
			fmt.Fprintf(
				a.out,
				"Current mode: %s\n"+
					"/y to switch to yolo mode (execute LM commands without confirmation)\n"+
					"/c to switch to confirm mode (ask for confirmation before executing LM commands)\n"+
					"/u to switch to human mode (execute commands issued by the user)\n"+
					"/m to enter multiline comment\n",
				a.InteractiveConfig.Mode,
			)
			continue
		}
		if nextMode, ok := modeCommands[line]; ok {
			if a.InteractiveConfig.Mode == nextMode {
				fmt.Fprintf(a.out, "Already in %s mode.\n", a.InteractiveConfig.Mode)
				continue
			}
			a.InteractiveConfig.Mode = nextMode
			fmt.Fprintf(a.out, "Switched to %s mode.\n", a.InteractiveConfig.Mode)
			return line
		}
		return line
	}
}

func (a *InteractiveAgent) readLine() (string, error) {
	line, err := a.reader.ReadString('\n')
	line = strings.TrimRight(line, "\r\n")
	return line, err
}

func (a *InteractiveAgent) readMultiline() string {
	fmt.Fprintln(a.out, "Enter multiline input (end with a single '.' line):")
	var lines []string
	for {
		line, err := a.readLine()
		if line == "." || err != nil {
			if line != "." && line != "" {
				lines = append(lines, line)
			}
			break
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
