package environments

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"chisel/internal/core"
	"chisel/internal/utils"
)

type DockerEnvironmentConfig struct {
	Image            string            `json:"image" yaml:"image"`
	Cwd              string            `json:"cwd" yaml:"cwd"`
	Env              map[string]string `json:"env" yaml:"env"`
	ForwardEnv       []string          `json:"forward_env" yaml:"forward_env"`
	Timeout          int               `json:"timeout" yaml:"timeout"`
	Executable       string            `json:"executable" yaml:"executable"`
	RunArgs          []string          `json:"run_args" yaml:"run_args"`
	ContainerTimeout string            `json:"container_timeout" yaml:"container_timeout"`
	PullTimeout      int               `json:"pull_timeout" yaml:"pull_timeout"`
	Interpreter      []string          `json:"interpreter" yaml:"interpreter"`
}

type DockerEnvironment struct {
	Config      DockerEnvironmentConfig
	ContainerID string
}

func NewDockerEnvironment(cfg DockerEnvironmentConfig) (*DockerEnvironment, error) {
	if cfg.Image == "" {
		return nil, fmt.Errorf("docker environment requires 'image'")
	}
	if cfg.Cwd == "" {
		cfg.Cwd = "/"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30
	}
	if cfg.Executable == "" {
		if v := os.Getenv("CHISEL_DOCKER_EXECUTABLE"); v != "" {
			cfg.Executable = v
		} else {
			cfg.Executable = "docker"
		}
	}
	if len(cfg.RunArgs) == 0 {
		cfg.RunArgs = []string{"--rm"}
	}
	if cfg.ContainerTimeout == "" {
		cfg.ContainerTimeout = "2h"
	}
	if cfg.PullTimeout <= 0 {
		cfg.PullTimeout = 120
	}
	if len(cfg.Interpreter) == 0 {
		cfg.Interpreter = []string{"bash", "-lc"}
	}

	env := &DockerEnvironment{Config: cfg}
	if err := env.startContainer(); err != nil {
		return nil, err
	}
	return env, nil
}

func (e *DockerEnvironment) startContainer() error {
	name := fmt.Sprintf("chisel-%d", time.Now().UnixNano())
	args := []string{"run", "-d", "--name", name, "-w", e.Config.Cwd}
	args = append(args, e.Config.RunArgs...)
	args = append(args, e.Config.Image, "sleep", e.Config.ContainerTimeout)

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(e.Config.PullTimeout)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, e.Config.Executable, args...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to start docker container: %w (%s)", err, strings.TrimSpace(stderr.String()))
	}
	e.ContainerID = strings.TrimSpace(stdout.String())
	return nil
}

func (e *DockerEnvironment) Execute(action core.Action, cwd string) (core.ExecOutput, error) {
	if e.ContainerID == "" {
		return core.ExecOutput{}, fmt.Errorf("container not started")
	}
	if cwd == "" {
		cwd = e.Config.Cwd
	}

	args := []string{"exec", "-w", cwd}
	for _, key := range e.Config.ForwardEnv {
		if val, ok := os.LookupEnv(key); ok {
			args = append(args, "-e", fmt.Sprintf("%s=%s", key, val))
		}
	}
	for k, v := range e.Config.Env {
		args = append(args, "-e", fmt.Sprintf("%s=%s", k, v))
	}
	args = append(args, e.ContainerID)
	args = append(args, e.Config.Interpreter...)
	args = append(args, action.Command)

	ctx, cancel := context.WithTimeout(context.Background(), time.Duration(e.Config.Timeout)*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, e.Config.Executable, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	var out core.ExecOutput
	err := cmd.Run()
	switch {
	case err == nil:
		out = core.ExecOutput{Output: buf.String(), ReturnCode: 0}
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		out = core.ExecOutput{
			Output:        buf.String(),
			ReturnCode:    -1,
			ExceptionInfo: fmt.Sprintf("Command timed out after %d seconds", e.Config.Timeout),
		}
	default:
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			out = core.ExecOutput{Output: buf.String(), ReturnCode: exitErr.ExitCode()}
		} else {
			out = core.ExecOutput{
				Output:        buf.String(),
				ReturnCode:    -1,
				ExceptionInfo: fmt.Sprintf("An error occurred while executing the command: %v", err),
			}
		}
	}

	if finErr := CheckFinished(out); finErr != nil {
		return out, finErr
	}
	return out, nil
}

func (e *DockerEnvironment) GetTemplateVars() map[string]any {
	return utils.RecursiveMerge(map[string]any{
		"image":   e.Config.Image,
		"cwd":     e.Config.Cwd,
		"timeout": e.Config.Timeout,
		"system":  runtime.GOOS,
		"release": "",
		"machine": runtime.GOARCH,
	})
}

func (e *DockerEnvironment) Serialize() map[string]any {
	return map[string]any{
		"info": map[string]any{
			"config": map[string]any{
				"environment":      e.Config,
				"environment_type": "environments.DockerEnvironment",
			},
		},
	}
}

func (e *DockerEnvironment) Close() error {
	if e.ContainerID == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = exec.CommandContext(ctx, e.Config.Executable, "rm", "-f", e.ContainerID).Run()
	e.ContainerID = ""
	return nil
}
