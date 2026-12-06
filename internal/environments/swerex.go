package environments

import (
	"fmt"
	"runtime"

	"chisel/internal/core"
	"chisel/internal/utils"
)

// SwerexDockerEnvironmentConfig mirrors SwerexDockerEnvironmentConfig.
type SwerexDockerEnvironmentConfig struct {
	Image                 string         `json:"image" yaml:"image"`
	Cwd                   string         `json:"cwd" yaml:"cwd"`
	Timeout               int            `json:"timeout" yaml:"timeout"`
	DeploymentExtraKwargs map[string]any `json:"deployment_extra_kwargs" yaml:"deployment_extra_kwargs"`
}

// SwerexDockerEnvironment runs commands inside a Docker container (mirroring swerex_docker).
type SwerexDockerEnvironment struct {
	*DockerEnvironment
	SwerexConfig SwerexDockerEnvironmentConfig
}

func NewSwerexDockerEnvironment(cfg SwerexDockerEnvironmentConfig) (*SwerexDockerEnvironment, error) {
	if cfg.Cwd == "" {
		cfg.Cwd = "/"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30
	}
	dockerEnv, err := NewDockerEnvironment(DockerEnvironmentConfig{
		Image:   cfg.Image,
		Cwd:     cfg.Cwd,
		Timeout: cfg.Timeout,
	})
	if err != nil {
		return nil, err
	}
	return &SwerexDockerEnvironment{
		DockerEnvironment: dockerEnv,
		SwerexConfig:      cfg,
	}, nil
}

func (e *SwerexDockerEnvironment) Serialize() map[string]any {
	return map[string]any{
		"info": map[string]any{
			"config": map[string]any{
				"environment":      e.SwerexConfig,
				"environment_type": "environments.SwerexDockerEnvironment",
			},
		},
	}
}

// SwerexModalEnvironmentConfig mirrors SwerexModalEnvironmentConfig.
type SwerexModalEnvironmentConfig struct {
	Image              string            `json:"image" yaml:"image"`
	Cwd                string            `json:"cwd" yaml:"cwd"`
	Timeout            int               `json:"timeout" yaml:"timeout"`
	Env                map[string]string `json:"env" yaml:"env"`
	StartupTimeout     float64           `json:"startup_timeout" yaml:"startup_timeout"`
	RuntimeTimeout     float64           `json:"runtime_timeout" yaml:"runtime_timeout"`
	DeploymentTimeout  float64           `json:"deployment_timeout" yaml:"deployment_timeout"`
	InstallPipx        bool              `json:"install_pipx" yaml:"install_pipx"`
	ModalSandboxKwargs map[string]any    `json:"modal_sandbox_kwargs" yaml:"modal_sandbox_kwargs"`
}

// SwerexModalEnvironment executes commands inside a Modal sandbox via the `modal` CLI.
type SwerexModalEnvironment struct {
	Config SwerexModalEnvironmentConfig
}

func NewSwerexModalEnvironment(cfg SwerexModalEnvironmentConfig) (*SwerexModalEnvironment, error) {
	if cfg.Image == "" {
		return nil, fmt.Errorf("swerex_modal environment requires 'image'")
	}
	if cfg.Cwd == "" {
		cfg.Cwd = "/"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 30
	}
	return &SwerexModalEnvironment{Config: cfg}, nil
}

func (e *SwerexModalEnvironment) Execute(action core.Action, cwd string) (core.ExecOutput, error) {
	workDir := cwd
	if workDir == "" {
		workDir = e.Config.Cwd
	}
	cmdStr := fmt.Sprintf("cd %q && %s", workDir, action.Command)
	args := []string{"run", "--image", e.Config.Image, "bash", "-c", cmdStr}
	out := runExecCommand("modal", args, e.Config.Timeout)
	if err := CheckFinished(out); err != nil {
		return out, err
	}
	return out, nil
}

func (e *SwerexModalEnvironment) GetTemplateVars() map[string]any {
	return utils.RecursiveMerge(map[string]any{
		"image":   e.Config.Image,
		"cwd":     e.Config.Cwd,
		"timeout": e.Config.Timeout,
		"system":  runtime.GOOS,
		"release": "",
		"machine": runtime.GOARCH,
	})
}

func (e *SwerexModalEnvironment) Serialize() map[string]any {
	return map[string]any{
		"info": map[string]any{
			"config": map[string]any{
				"environment":      e.Config,
				"environment_type": "environments.SwerexModalEnvironment",
			},
		},
	}
}

func (e *SwerexModalEnvironment) Close() error {
	return nil
}
