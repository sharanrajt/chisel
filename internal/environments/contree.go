package environments

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"runtime"
	"strings"
	"time"

	"chisel/internal/core"
	"chisel/internal/utils"
)

type ContreeConfig struct {
	BaseURL string `json:"base_url" yaml:"base_url"`
	Token   string `json:"token" yaml:"token"`
}

type ContreeEnvironmentConfig struct {
	ContreeConfig  ContreeConfig     `json:"contree_config" yaml:"contree_config"`
	Image          string            `json:"image" yaml:"image"`
	ImageTag       string            `json:"image_tag" yaml:"image_tag"`
	Cwd            string            `json:"cwd" yaml:"cwd"`
	CwdAutoCreate  bool              `json:"cwd_auto_create" yaml:"cwd_auto_create"`
	Env            map[string]string `json:"env" yaml:"env"`
	ForwardEnv     []string          `json:"forward_env" yaml:"forward_env"`
	Interpreter    []string          `json:"interpreter" yaml:"interpreter"`
	Timeout        int               `json:"timeout" yaml:"timeout"`
	ImportUsername string            `json:"import_username" yaml:"import_username"`
	ImportPassword string            `json:"import_password" yaml:"import_password"`
}

// ContreeEnvironment executes commands in a ConTree container via its HTTP REST API.
type ContreeEnvironment struct {
	Config    ContreeEnvironmentConfig
	SessionID string
	Client    *http.Client
}

func NewContreeEnvironment(cfg ContreeEnvironmentConfig) (*ContreeEnvironment, error) {
	if cfg.Image == "" {
		return nil, fmt.Errorf("contree environment requires 'image'")
	}
	if cfg.Cwd == "" {
		cfg.Cwd = "/"
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = 100
	}
	if len(cfg.Interpreter) == 0 {
		cfg.Interpreter = []string{"bash", "-c"}
	}
	if cfg.ContreeConfig.BaseURL == "" {
		cfg.ContreeConfig.BaseURL = os.Getenv("CONTREE_BASE_URL")
	}
	if cfg.ContreeConfig.Token == "" {
		cfg.ContreeConfig.Token = os.Getenv("CONTREE_TOKEN")
	}
	if cfg.ContreeConfig.BaseURL == "" {
		return nil, fmt.Errorf("contree environment requires contree_config.base_url or CONTREE_BASE_URL")
	}

	env := &ContreeEnvironment{
		Config: cfg,
		Client: &http.Client{Timeout: time.Duration(cfg.Timeout+30) * time.Second},
	}
	if err := env.createSession(); err != nil {
		return nil, err
	}
	if cfg.CwdAutoCreate && cfg.Cwd != "" && cfg.Cwd != "/" {
		if _, err := env.Execute(core.Action{Command: fmt.Sprintf("mkdir -p %q", cfg.Cwd)}, "/"); err != nil {
			return nil, err
		}
	}
	return env, nil
}

func (e *ContreeEnvironment) createSession() error {
	payload := map[string]any{
		"image": e.Config.Image,
		"tag":   e.Config.ImageTag,
	}
	respMap, err := e.postJSON("/v1/sessions", payload)
	if err != nil {
		return fmt.Errorf("create contree session: %w", err)
	}
	id, _ := respMap["id"].(string)
	if id == "" {
		id, _ = respMap["session_id"].(string)
	}
	if id == "" {
		return fmt.Errorf("contree session response missing id: %v", respMap)
	}
	e.SessionID = id
	return nil
}

func (e *ContreeEnvironment) Execute(action core.Action, cwd string) (core.ExecOutput, error) {
	workDir := cwd
	if workDir == "" {
		workDir = e.Config.Cwd
	}
	envMap := make(map[string]string)
	for _, k := range e.Config.ForwardEnv {
		if val, ok := os.LookupEnv(k); ok {
			envMap[k] = val
		}
	}
	for k, v := range e.Config.Env {
		envMap[k] = v
	}

	shellCmd := fmt.Sprintf("%s %q", strings.Join(e.Config.Interpreter, " "), action.Command)
	respMap, err := e.postJSON(fmt.Sprintf("/v1/sessions/%s/run", e.SessionID), map[string]any{
		"shell":      shellCmd,
		"cwd":        workDir,
		"timeout":    e.Config.Timeout,
		"disposable": false,
		"env":        envMap,
	})
	if err != nil {
		out := core.ExecOutput{
			ReturnCode:    -1,
			ExceptionInfo: fmt.Sprintf("An error occurred while executing the command: %v", err),
		}
		return out, nil
	}

	stdout, _ := respMap["stdout"].(string)
	stderr, _ := respMap["stderr"].(string)
	exitCode := 0
	if ec, ok := respMap["exit_code"].(float64); ok {
		exitCode = int(ec)
	}
	out := core.ExecOutput{
		Output:     stdout + stderr,
		ReturnCode: exitCode,
	}
	if finErr := CheckFinished(out); finErr != nil {
		return out, finErr
	}
	return out, nil
}

func (e *ContreeEnvironment) postJSON(path string, payload map[string]any) (map[string]any, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	url := strings.TrimRight(e.Config.ContreeConfig.BaseURL, "/") + path
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if e.Config.ContreeConfig.Token != "" {
		req.Header.Set("Authorization", "Bearer "+e.Config.ContreeConfig.Token)
	}
	resp, err := e.Client.Do(req)
	if err != nil {
		return nil, err
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("HTTP %d: %s", resp.StatusCode, string(raw))
	}
	var out map[string]any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (e *ContreeEnvironment) GetTemplateVars() map[string]any {
	return utils.RecursiveMerge(map[string]any{
		"image":   e.Config.Image,
		"cwd":     e.Config.Cwd,
		"timeout": e.Config.Timeout,
		"system":  runtime.GOOS,
		"release": "",
		"machine": runtime.GOARCH,
	})
}

func (e *ContreeEnvironment) Serialize() map[string]any {
	safeCfg := e.Config
	if safeCfg.ContreeConfig.Token != "" {
		safeCfg.ContreeConfig.Token = "***"
	}
	if safeCfg.ImportPassword != "" {
		safeCfg.ImportPassword = "***"
	}
	return map[string]any{
		"info": map[string]any{
			"config": map[string]any{
				"environment":      safeCfg,
				"environment_type": "environments.ContreeEnvironment",
			},
		},
	}
}

func (e *ContreeEnvironment) Close() error {
	return nil
}
