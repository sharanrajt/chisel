package environments

import (
	"errors"
	"testing"

	"chisel/internal/core"
)

func TestLocalEnvironmentExecuteAndSubmit(t *testing.T) {
	env, err := NewEnvironment(map[string]any{
		"environment_class": "local",
		"env":               map[string]string{"CHISEL_TEST_VAR": "hello_env"},
	}, "local")
	if err != nil {
		t.Fatalf("NewEnvironment: %v", err)
	}
	defer env.Close()

	out, err := env.Execute(core.Action{Command: "echo $CHISEL_TEST_VAR"}, "")
	if err != nil {
		t.Fatalf("Execute failed: %v", err)
	}
	if out.ReturnCode != 0 || out.Output != "hello_env\n" {
		t.Fatalf("unexpected output: %+v", out)
	}

	_, err = env.Execute(core.Action{Command: "printf 'COMPLETE_TASK_AND_SUBMIT_FINAL_OUTPUT\npatch_content'"}, "")
	var subErr *core.SubmittedError
	if !errors.As(err, &subErr) {
		t.Fatalf("expected SubmittedError, got %v", err)
	}
	if subErr.Messages[0].Extra["submission"] != "patch_content" {
		t.Fatalf("unexpected submission: %+v", subErr.Messages[0].Extra)
	}
}

func TestEnvironmentRegistryValidation(t *testing.T) {
	for _, cls := range []string{"docker", "singularity", "contree", "swerex_docker", "swerex_modal"} {
		if _, err := NewEnvironment(map[string]any{"environment_class": cls}, ""); err == nil {
			t.Fatalf("expected validation error when image/config missing for %q", cls)
		}
	}
	if _, err := NewEnvironment(map[string]any{"environment_class": "unknown_env"}, ""); err == nil {
		t.Fatal("expected error for unknown environment type")
	}
}
