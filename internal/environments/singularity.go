package environments

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"chisel/internal/core"
	"chisel/internal/utils"
)

type SingularityEnvironmentConfig struct {
	Image               string            `json:"image" yaml:"image"`
	Cwd                 string            `json:"cwd" yaml:"cwd"`
	Env                 map[string]string `json:"env" yaml:"env"`
	ForwardEnv          []string          `json:"forward_env" yaml:"forward_env"`
	Timeout             int               `json:"timeout" yaml:"timeout"`
	Executable          string            `json:"executable" yaml:"executable"`
	SandboxBuildRetries int               `json:"sandbox_build_retries" yaml:"sandbox_build_retries"`
	GlobalArgs          []string          `json:"global_args" yaml:"global_args"`
	ExecArgs            []string          `json:"exec_args" yaml:"exec_args"`
}

type SingularityEnvironment struct {
	Config     SingularityEnvironmentConfig
	SandboxDir string
}

func NewSingularityEnvironment(cfg SingularityEnvironmentConfig) (*SingularityEnvironment, error) {
	if cfg.Image == "" {
		return nil, fmt.Errorf("singularity environment requires 'image'")
	}
	if cfg.Cwd == "" {
		cfg.Cwd = "/"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30
	}
	if cfg.Executable == "" {
		if v := os.Getenv("CHISEL_SINGULARITY_EXECUTABLE"); v != "" {
			cfg.Executable = v
		} else {
			cfg.Executable = "singularity"
		}
	}
	if cfg.SandboxBuildRetries <= 0 {
		cfg.SandboxBuildRetries = 3
	}
	if len(cfg.GlobalArgs) == 0 {
		cfg.GlobalArgs = []string{"--quiet"}
	}
	if len(cfg.ExecArgs) == 0 {
		cfg.ExecArgs = []string{"--contain", "--cleanenv", "--fakeroot"}
	}

	env := &SingularityEnvironment{Config: cfg}
	if err := env.buildSandbox(); err != nil {
		return nil, err
	}
	return env, nil
}

func (e *SingularityEnvironment) buildSandbox() error {
	var lastErr error
	for attempt := 0; attempt < e.Config.SandboxBuildRetries; attempt++ {
		dir := filepath.Join(os.TempDir(), fmt.Sprintf("chisel-%d", time.Now().UnixNano()))
		out := runExecCommand(e.Config.Executable, []string{"build", "--sandbox", dir, e.Config.Image}, 300)
		if out.ReturnCode == 0 && out.ExceptionInfo == "" {
			e.SandboxDir = dir
			return nil
		}
		_ = os.RemoveAll(dir)
		lastErr = fmt.Errorf("singularity build failed (attempt %d/%d): %s %s", attempt+1, e.Config.SandboxBuildRetries, out.ExceptionInfo, out.Output)
	}
	return lastErr
}

func (e *SingularityEnvironment) Execute(action core.Action, cwd string) (core.ExecOutput, error) {
	args := append([]string{}, e.Config.GlobalArgs...)
	args = append(args, "exec")
	args = append(args, e.Config.ExecArgs...)

	workDir := cwd
	if workDir == "" {
		workDir = e.Config.Cwd
	}
	if workDir != "" && workDir != "/" {
		args = append(args, "--pwd", workDir)
	}
	for _, k := range e.Config.ForwardEnv {
		if val, ok := os.LookupEnv(k); ok {
			args = append(args, "--env", fmt.Sprintf("%s=%s", k, val))
		}
	}
	for k, v := range e.Config.Env {
		args = append(args, "--env", fmt.Sprintf("%s=%s", k, v))
	}
	args = append(args, "--writable", e.SandboxDir, "bash", "-c", action.Command)

	out := runExecCommand(e.Config.Executable, args, e.Config.Timeout)
	if err := CheckFinished(out); err != nil {
		return out, err
	}
	return out, nil
}

func (e *SingularityEnvironment) GetTemplateVars() map[string]any {
	return utils.RecursiveMerge(map[string]any{
		"image":   e.Config.Image,
		"cwd":     e.Config.Cwd,
		"timeout": e.Config.Timeout,
		"system":  runtime.GOOS,
		"release": "",
		"machine": runtime.GOARCH,
	})
}

func (e *SingularityEnvironment) Serialize() map[string]any {
	return map[string]any{
		"info": map[string]any{
			"config": map[string]any{
				"environment":      e.Config,
				"environment_type": "environments.SingularityEnvironment",
			},
		},
	}
}

func (e *SingularityEnvironment) Close() error {
	if e.SandboxDir != "" {
		err := os.RemoveAll(e.SandboxDir)
		e.SandboxDir = ""
		return err
	}
	return nil
}
