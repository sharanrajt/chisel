package benchmarks

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSWEBenchHelpersAndProgress(t *testing.T) {
	img := GetSWEBenchDockerImageName(map[string]any{"instance_id": "django__django-12345"})
	want := "docker.io/swebench/sweb.eval.x86_64.django_1776_django-12345:latest"
	if img != want {
		t.Fatalf("expected %q, got %q", want, img)
	}

	tmpDir := t.TempDir()
	jsonlPath := filepath.Join(tmpDir, "data.jsonl")
	err := os.WriteFile(jsonlPath, []byte(
		`{"instance_id":"b_2","problem_statement":"two"}`+"\n"+
			`{"instance_id":"a_1","problem_statement":"one"}`+"\n"+
			`{"instance_id":"b_3","problem_statement":"three"}`+"\n",
	), 0o644)
	if err != nil {
		t.Fatalf("write jsonl: %v", err)
	}

	items, err := LoadDatasetInstances(jsonlPath, "test")
	if err != nil || len(items) != 3 {
		t.Fatalf("LoadDatasetInstances: %v len=%d", err, len(items))
	}

	filtered, err := FilterInstances(items, "^b_", "0:1", false)
	if err != nil || len(filtered) != 1 || filtered[0]["instance_id"] != "b_2" {
		t.Fatalf("FilterInstances: %v %+v", err, filtered)
	}

	reportPath := filepath.Join(tmpDir, "exit.yaml")
	pm := NewProgressManager(1, reportPath)
	pm.OnInstanceStart("a_1")
	pm.OnInstanceEnd("a_1", "Submitted")
	if _, err := os.Stat(reportPath); err != nil {
		t.Fatalf("expected YAML report at %q: %v", reportPath, err)
	}
}
