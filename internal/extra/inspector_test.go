package extra

import (
	"os"
	"path/filepath"
	"testing"

	"chisel/internal/core"
)

func TestMessagesToStepsAndLoadTrajectory(t *testing.T) {
	msgs := []core.Message{
		{Role: "system", Content: "sys"},
		{Role: "user", Content: "task"},
		{Role: "assistant", Content: "step1"},
		{Role: "tool", Content: "obs1"},
		{Role: "exit", Content: "done"},
	}
	steps := MessagesToSteps(msgs)
	if len(steps) != 2 {
		t.Fatalf("expected 2 steps, got %d", len(steps))
	}

	dir := t.TempDir()
	trajFile := filepath.Join(dir, "sample.traj.json")
	if err := os.WriteFile(trajFile, []byte(`{"messages":[{"role":"user","content":"hi"}]}`), 0o644); err != nil {
		t.Fatalf("write traj: %v", err)
	}
	files, err := LoadTrajectoryFiles(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("LoadTrajectoryFiles: %v %v", err, files)
	}
	loaded, err := LoadTrajectoryMessages(files[0])
	if err != nil || len(loaded) != 1 {
		t.Fatalf("LoadTrajectoryMessages: %v %v", err, loaded)
	}
}
