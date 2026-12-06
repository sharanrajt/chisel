package config

import (
	"os"
	"path/filepath"
	"testing"

	"chisel/internal/utils"
)

func TestAllBuiltinConfigsLoadAndRenderTemplates(t *testing.T) {
	specs := []string{
		"chisel.yaml",
		"default.yaml",
		"chisel_textbased.yaml",
		"swebench.yaml",
		"swebench_backticks.yaml",
		"swebench_modal.yaml",
		"swebench_xml.yaml",
		"programbench.yaml",
	}

	tmplData := map[string]any{
		"task":                    "Fix bug",
		"system":                  "darwin",
		"release":                 "24.0",
		"machine":                 "arm64",
		"step_limit":              100,
		"n_model_calls":           5,
		"wall_time_limit_seconds": 3600,
		"elapsed_seconds":         120,
		"output": map[string]any{
			"output":         "ok",
			"returncode":     0,
			"exception_info": "",
		},
		"error":          "bad format",
		"finish_reason":  "stop",
		"has_tool_calls": false,
		"actions":        []string{},
	}

	for _, spec := range specs {
		cfg, err := GetConfigFromSpec(spec)
		if err != nil {
			t.Fatalf("GetConfigFromSpec(%q): %v", spec, err)
		}
		if agentMap, ok := cfg["agent"].(map[string]any); ok {
			if sys, ok := agentMap["system_template"].(string); ok {
				if _, err := utils.RenderTemplate(sys, tmplData); err != nil {
					t.Fatalf("%s system_template render failed: %v", spec, err)
				}
			}
			if inst, ok := agentMap["instance_template"].(string); ok {
				if _, err := utils.RenderTemplate(inst, tmplData); err != nil {
					t.Fatalf("%s instance_template render failed: %v", spec, err)
				}
			}
		}
		if modelMap, ok := cfg["model"].(map[string]any); ok {
			if obs, ok := modelMap["observation_template"].(string); ok {
				if _, err := utils.RenderTemplate(obs, tmplData); err != nil {
					t.Fatalf("%s observation_template render failed: %v", spec, err)
				}
			}
			if fmtErr, ok := modelMap["format_error_template"].(string); ok {
				if _, err := utils.RenderTemplate(fmtErr, tmplData); err != nil {
					t.Fatalf("%s format_error_template render failed: %v", spec, err)
				}
			}
		}
	}
}

func TestDotEnvRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".env")
	t.Cleanup(func() { _ = os.Unsetenv("CHISEL_TEST_KEY") })

	if err := SetDotEnvKey(path, "CHISEL_TEST_KEY", "abc123"); err != nil {
		t.Fatalf("SetDotEnvKey: %v", err)
	}
	_ = os.Unsetenv("CHISEL_TEST_KEY")
	if err := LoadDotEnv(path); err != nil {
		t.Fatalf("LoadDotEnv: %v", err)
	}
	if got := os.Getenv("CHISEL_TEST_KEY"); got != "abc123" {
		t.Fatalf("expected abc123, got %q", got)
	}
	if err := UnsetDotEnvKey(path, "CHISEL_TEST_KEY"); err != nil {
		t.Fatalf("UnsetDotEnvKey: %v", err)
	}
	if got := os.Getenv("CHISEL_TEST_KEY"); got != "" {
		t.Fatalf("expected unset env, got %q", got)
	}
}
