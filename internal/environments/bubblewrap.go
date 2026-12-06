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

type BubblewrapEnvironmentConfig struct {
	Cwd         string            `json:"cwd" yaml:"cwd"`
	Env         map[string]string `json:"env" yaml:"env"`
	Timeout     int               `json:"timeout" yaml:"timeout"`
	Executable  string            `json:"executable" yaml:"executable"`
	WrapperArgs []string          `json:"wrapper_args" yaml:"wrapper_args"`
}

var defaultBubblewrapArgs = []string{
	"--unshare-user-try",
	"--ro-bind", "/usr", "/usr",
	"--ro-bind", "/bin", "/bin",
	"--ro-bind", "/lib", "/lib",
	"--ro-bind", "/lib64", "/lib64",
	"--ro-bind", "/etc", "/etc",
	"--tmpfs", "/tmp",
	"--proc", "/proc",
	"--dev", "/dev",
	"--new-session",
	"--setenv", "PATH", "/usr/local/bin:/usr/sbin:/usr/bin:/bin",
}

type BubblewrapEnvironment struct {
	Config     BubblewrapEnvironmentConfig
	WorkingDir string
}

func NewBubblewrapEnvironment(cfg BubblewrapEnvironmentConfig) (*BubblewrapEnvironment, error) {
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30
	}
	if cfg.Executable == "" {
		if v := os.Getenv("CHISEL_BUBBLEWRAP_EXECUTABLE"); v != "" {
			cfg.Executable = v
		} else {
			cfg.Executable = "bwrap"
		}
	}
	if len(cfg.WrapperArgs) == 0 {
		cfg.WrapperArgs = append([]string{}, defaultBubblewrapArgs...)
	}

	workDir := filepath.Join(os.TempDir(), fmt.Sprintf("chisel-%d", time.Now().UnixNano()))
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		return nil, err
	}
	return &BubblewrapEnvironment{Config: cfg, WorkingDir: workDir}, nil
}

func (e *BubblewrapEnvironment) Execute(action core.Action, cwd string) (core.ExecOutput, error) {
	workDir := cwd
	if workDir == "" {
		workDir = e.Config.Cwd
	}
	if workDir == "" {
		workDir = e.WorkingDir
	}

	args := append([]string{}, e.Config.WrapperArgs...)
	args = append(args, "--bind", workDir, workDir, "--chdir", workDir)
	for k, v := range e.Config.Env {
		args = append(args, "--setenv", k, v)
	}
	args = append(args, "bash", "-c", action.Command)

	out := runExecCommand(e.Config.Executable, args, e.Config.Timeout)
	if err := CheckFinished(out); err != nil {
		return out, err
	}
	return out, nil
}

func (e *BubblewrapEnvironment) GetTemplateVars() map[string]any {
	return utils.RecursiveMerge(map[string]any{
		"cwd":     e.Config.Cwd,
		"timeout": e.Config.Timeout,
		"system":  runtime.GOOS,
		"release": "",
		"machine": runtime.GOARCH,
	})
}

func (e *BubblewrapEnvironment) Serialize() map[string]any {
	return map[string]any{
		"info": map[string]any{
			"config": map[string]any{
				"environment":      e.Config,
				"environment_type": "environments.BubblewrapEnvironment",
			},
		},
	}
}

func (e *BubblewrapEnvironment) Close() error {
	if e.WorkingDir != "" {
		err := os.RemoveAll(e.WorkingDir)
		e.WorkingDir = ""
		return err
	}
	return nil
}
