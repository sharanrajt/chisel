package agents

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"chisel/internal/config"
	"chisel/internal/environments"
	"chisel/internal/models"
	"chisel/internal/utils"
)

func TestDefaultAgentDeterministicRun(t *testing.T) {
	cfgMap, err := config.GetConfigFromSpec("chisel.yaml")
	if err != nil {
		t.Fatalf("load chisel.yaml: %v", err)
	}

	trajPath := filepath.Join(t.TempDir(), "traj.json")
	merged := utils.RecursiveMerge(cfgMap, map[string]any{
		"agent": map[string]any{
			"output_path": trajPath,
			"cost_limit":  10.0,
		},
		"model": map[string]any{
			"model_class": "deterministic",
			"outputs": []string{
				"echo hello_from_chisel",
				"echo COMPLETE_TASK_AND_SUBMIT_FINAL_OUTPUT\necho done",
			},
		},
	})

	modelCfg, _ := merged["model"].(map[string]any)
	model, err := models.NewModel("", modelCfg)
	if err != nil {
		t.Fatalf("new model: %v", err)
	}

	envCfg, _ := merged["environment"].(map[string]any)
	env, err := environments.NewEnvironment(envCfg, "local")
	if err != nil {
		t.Fatalf("new env: %v", err)
	}
	defer env.Close()

	agentCfg, _ := merged["agent"].(map[string]any)
	agent, err := NewAgent(model, env, agentCfg, "default")
	if err != nil {
		t.Fatalf("new agent: %v", err)
	}

	res, err := agent.Run("Print hello and finish", nil)
	if err != nil {
		t.Fatalf("agent run failed: %v", err)
	}
	if got := res["exit_status"]; got != "Submitted" {
		t.Fatalf("expected exit_status=Submitted, got %v", got)
	}

	raw, err := os.ReadFile(trajPath)
	if err != nil {
		t.Fatalf("read trajectory file: %v", err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("unmarshal trajectory json: %v", err)
	}
	if parsed["trajectory_format"] != "chisel-1.1" {
		t.Fatalf("unexpected trajectory_format: %v", parsed["trajectory_format"])
	}
}
