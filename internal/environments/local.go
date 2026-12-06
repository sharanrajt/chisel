package environments

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"syscall"
	"time"

	"chisel/internal/core"
	"chisel/internal/utils"
)

type LocalEnvironmentConfig struct {
	Cwd     string            `json:"cwd" yaml:"cwd"`
	Env     map[string]string `json:"env" yaml:"env"`
	Timeout int               `json:"timeout" yaml:"timeout"`
}

type LocalEnvironment struct {
	Config LocalEnvironmentConfig
}

func NewLocalEnvironment(cfg LocalEnvironmentConfig) *LocalEnvironment {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30
	}
	if cfg.Env == nil {
		cfg.Env = make(map[string]string)
	}
	return &LocalEnvironment{Config: cfg}
}

func (e *LocalEnvironment) Execute(action core.Action, cwd string) (core.ExecOutput, error) {
	if cwd == "" {
		cwd = e.Config.Cwd
	}
	if cwd == "" {
		var err error
		cwd, err = os.Getwd()
		if err != nil {
			return core.ExecOutput{}, err
		}
	}

	out := runLocalCommand(action.Command, cwd, mergeEnv(e.Config.Env), e.Config.Timeout)
	if err := CheckFinished(out); err != nil {
		return out, err
	}
	return out, nil
}

func (e *LocalEnvironment) GetTemplateVars() map[string]any {
	envMap := make(map[string]any)
	for _, kv := range os.Environ() {
		for i := 0; i < len(kv); i++ {
			if kv[i] == '=' {
				envMap[kv[:i]] = kv[i+1:]
				break
			}
		}
	}
	return utils.RecursiveMerge(
		map[string]any{
			"cwd":     e.Config.Cwd,
			"timeout": e.Config.Timeout,
			"system":  runtime.GOOS,
			"release": "",
			"machine": runtime.GOARCH,
		},
		envMap,
	)
}

func (e *LocalEnvironment) Serialize() map[string]any {
	return map[string]any{
		"info": map[string]any{
			"config": map[string]any{
				"environment":      e.Config,
				"environment_type": "environments.LocalEnvironment",
			},
		},
	}
}

func (e *LocalEnvironment) Close() error {
	return nil
}

func mergeEnv(overrides map[string]string) []string {
	merged := make(map[string]string)
	for _, kv := range os.Environ() {
		for i := 0; i < len(kv); i++ {
			if kv[i] == '=' {
				merged[kv[:i]] = kv[i+1:]
				break
			}
		}
	}
	for k, v := range overrides {
		merged[k] = v
	}
	res := make([]string, 0, len(merged))
	for k, v := range merged {
		res = append(res, k+"="+v)
	}
	return res
}

func runLocalCommand(command, cwd string, env []string, timeoutSec int) core.ExecOutput {
	cmd := exec.Command("bash", "-c", command)
	cmd.Dir = cwd
	cmd.Env = env
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	if err := cmd.Start(); err != nil {
		return core.ExecOutput{
			Output:        "",
			ReturnCode:    -1,
			ExceptionInfo: fmt.Sprintf("An error occurred while starting the command: %v", err),
		}
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	timer := time.NewTimer(time.Duration(timeoutSec) * time.Second)
	defer timer.Stop()

	select {
	case err := <-done:
		if err == nil {
			return core.ExecOutput{Output: buf.String(), ReturnCode: 0}
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return core.ExecOutput{Output: buf.String(), ReturnCode: exitErr.ExitCode()}
		}
		return core.ExecOutput{
			Output:        buf.String(),
			ReturnCode:    -1,
			ExceptionInfo: fmt.Sprintf("An error occurred while executing the command: %v", err),
		}
	case <-timer.C:
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
		return core.ExecOutput{
			Output:        buf.String(),
			ReturnCode:    -1,
			ExceptionInfo: fmt.Sprintf("Command timed out after %d seconds", timeoutSec),
		}
	}
}
