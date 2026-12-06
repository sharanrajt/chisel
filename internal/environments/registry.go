package environments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"chisel/internal/core"
	"chisel/internal/utils"
)

const SubmitSentinel = "COMPLETE_TASK_AND_SUBMIT_FINAL_OUTPUT"

// CheckFinished inspects command output for the completion sentinel.
func CheckFinished(out core.ExecOutput) error {
	trimmed := strings.TrimLeft(out.Output, " \t\r\n")
	if trimmed == "" || out.ReturnCode != 0 {
		return nil
	}
	firstLine, rest, found := strings.Cut(trimmed, "\n")
	if strings.TrimSpace(firstLine) == SubmitSentinel {
		submission := ""
		if found {
			submission = rest
		}
		return core.NewSubmittedError(core.Message{
			Role:    "exit",
			Content: submission,
			Extra: map[string]any{
				"exit_status": "Submitted",
				"submission":  submission,
			},
		})
	}
	return nil
}

// runExecCommand runs an external command with a timeout and combined stdout/stderr capture.
func runExecCommand(executable string, args []string, timeoutSec int) core.ExecOutput {
	if timeoutSec <= 0 {
		timeoutSec = 30
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(timeoutSec)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, executable, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	err := cmd.Run()
	switch {
	case err == nil:
		return core.ExecOutput{Output: buf.String(), ReturnCode: 0}
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return core.ExecOutput{
			Output:        buf.String(),
			ReturnCode:    -1,
			ExceptionInfo: fmt.Sprintf("Command timed out after %d seconds", timeoutSec),
		}
	default:
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return core.ExecOutput{Output: buf.String(), ReturnCode: exitErr.ExitCode()}
		}
		return core.ExecOutput{
			Output:        buf.String(),
			ReturnCode:    -1,
			ExceptionInfo: fmt.Sprintf("An error occurred while executing the command: %v", err),
		}
	}
}

// NewEnvironment constructs an Environment from a config map.
func NewEnvironment(cfg map[string]any, defaultType string) (core.Environment, error) {
	c := utils.DeepCopyMap(cfg)
	envType := defaultType
	if raw, ok := c["environment_class"].(string); ok && raw != "" {
		envType = raw
	}
	delete(c, "environment_class")

	rawJSON, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}

	switch envType {
	case "", "local":
		var localCfg LocalEnvironmentConfig
		if err := json.Unmarshal(rawJSON, &localCfg); err != nil {
			return nil, fmt.Errorf("invalid local environment config: %w", err)
		}
		return NewLocalEnvironment(localCfg), nil
	case "docker":
		var dockerCfg DockerEnvironmentConfig
		if err := json.Unmarshal(rawJSON, &dockerCfg); err != nil {
			return nil, fmt.Errorf("invalid docker environment config: %w", err)
		}
		return NewDockerEnvironment(dockerCfg)
	case "singularity":
		var sCfg SingularityEnvironmentConfig
		if err := json.Unmarshal(rawJSON, &sCfg); err != nil {
			return nil, fmt.Errorf("invalid singularity environment config: %w", err)
		}
		return NewSingularityEnvironment(sCfg)
	case "bubblewrap":
		var bCfg BubblewrapEnvironmentConfig
		if err := json.Unmarshal(rawJSON, &bCfg); err != nil {
			return nil, fmt.Errorf("invalid bubblewrap environment config: %w", err)
		}
		return NewBubblewrapEnvironment(bCfg)
	case "contree":
		var cCfg ContreeEnvironmentConfig
		if err := json.Unmarshal(rawJSON, &cCfg); err != nil {
			return nil, fmt.Errorf("invalid contree environment config: %w", err)
		}
		return NewContreeEnvironment(cCfg)
	case "swerex_docker":
		var sdCfg SwerexDockerEnvironmentConfig
		if err := json.Unmarshal(rawJSON, &sdCfg); err != nil {
			return nil, fmt.Errorf("invalid swerex_docker environment config: %w", err)
		}
		return NewSwerexDockerEnvironment(sdCfg)
	case "swerex_modal":
		var smCfg SwerexModalEnvironmentConfig
		if err := json.Unmarshal(rawJSON, &smCfg); err != nil {
			return nil, fmt.Errorf("invalid swerex_modal environment config: %w", err)
		}
		return NewSwerexModalEnvironment(smCfg)
	default:
		return nil, fmt.Errorf("unknown environment type: %q (available: local, docker, singularity, bubblewrap, contree, swerex_docker, swerex_modal)", envType)
	}
}
