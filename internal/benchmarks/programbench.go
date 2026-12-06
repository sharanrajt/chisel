package benchmarks

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"chisel/internal/agents"
	"chisel/internal/core"
	"chisel/internal/environments"
	"chisel/internal/models"
	"chisel/internal/utils"
)

const programBenchImageTag = "task_cleanroom_v6"

// CopySubmission archives src inside a DockerEnvironment and copies it to dest.
func CopySubmission(env core.Environment, dest, src string) error {
	if src == "" {
		src = "/workspace"
	}
	de, ok := env.(*environments.DockerEnvironment)
	if !ok || de.ContainerID == "" {
		return fmt.Errorf("copy_submission requires a started DockerEnvironment")
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	containerTar := "/tmp/_submission.tar.gz"
	if _, err := de.Execute(core.Action{Command: fmt.Sprintf("tar -czf %s -C %s .", containerTar, src)}, ""); err != nil {
		return err
	}
	cmd := exec.Command(de.Config.Executable, "cp", fmt.Sprintf("%s:%s", de.ContainerID, containerTar), dest)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("docker cp failed: %w (%s)", err, string(out))
	}
	return nil
}

func stripRawOutputFromTrajectory(data map[string]any) map[string]any {
	msgs, ok := data["messages"].([]core.Message)
	if !ok {
		return data
	}
	cleaned := make([]core.Message, len(msgs))
	for i, msg := range msgs {
		copied := msg
		if msg.Extra != nil {
			ex := utils.DeepCopyMap(msg.Extra)
			delete(ex, "raw_output")
			copied.Extra = ex
		}
		cleaned[i] = copied
	}
	data["messages"] = cleaned
	return data
}

func RunProgramBench(args []string) error {
	var (
		datasetPath  string
		sliceSpec    string
		filterSpec   string
		shuffle      bool
		outputDir    string
		workers      int
		modelName    string
		modelClass   string
		redoExisting bool
		configSpecs  stringSliceFlag
		envClass     string
	)
	fs := flag.NewFlagSet("programbench", flag.ContinueOnError)
	fs.StringVar(&datasetPath, "dataset", os.Getenv("PROGRAMBENCH_DATASET_PATH"), "Path to ProgramBench instances JSON/JSONL")
	fs.StringVar(&sliceSpec, "slice", "", "Slice specification (e.g. 0:5)")
	fs.StringVar(&filterSpec, "filter", "", "Regex filter on instance_id")
	fs.BoolVar(&shuffle, "shuffle", false, "Shuffle instances")
	fs.StringVar(&outputDir, "o", "", "Output directory")
	fs.StringVar(&outputDir, "output", "", "Output directory")
	fs.IntVar(&workers, "w", 1, "Parallel worker count")
	fs.IntVar(&workers, "workers", 1, "Parallel worker count")
	fs.StringVar(&modelName, "m", "", "Model name")
	fs.StringVar(&modelName, "model", "", "Model name")
	fs.StringVar(&modelClass, "model-class", "", "Model class")
	fs.BoolVar(&redoExisting, "redo-existing", false, "Redo existing instances")
	fs.Var(&configSpecs, "c", "Config spec (repeatable)")
	fs.Var(&configSpecs, "config", "Config spec (repeatable)")
	fs.StringVar(&envClass, "environment-class", "", "Environment class")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if datasetPath == "" {
		return fmt.Errorf("programbench requires --dataset <path.json|jsonl> (or PROGRAMBENCH_DATASET_PATH)")
	}
	if outputDir == "" {
		outputDir = fmt.Sprintf("programbench_results_%d", time.Now().Unix())
	}
	if len(configSpecs) == 0 {
		configSpecs = []string{"programbench.yaml"}
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return err
	}

	instances, err := LoadDatasetInstances(datasetPath, "test")
	if err != nil {
		return err
	}
	instances, err = FilterInstances(instances, filterSpec, sliceSpec, shuffle)
	if err != nil {
		return err
	}
	if !redoExisting {
		var remaining []map[string]any
		for _, inst := range instances {
			iid, _ := inst["instance_id"].(string)
			if _, err := os.Stat(filepath.Join(outputDir, iid, "submission.tar.gz")); os.IsNotExist(err) {
				remaining = append(remaining, inst)
			}
		}
		instances = remaining
	}

	merged, err := mergeConfigSpecs(configSpecs, map[string]any{
		"environment": map[string]any{"environment_class": unsetIfEmpty(envClass)},
		"model":       map[string]any{"model_name": unsetIfEmpty(modelName), "model_class": unsetIfEmpty(modelClass)},
	})
	if err != nil {
		return err
	}

	pm := NewProgressManager(len(instances), filepath.Join(outputDir, fmt.Sprintf("exit_statuses_%d.yaml", time.Now().Unix())))
	runBatchWorkers(workers, instances, func(inst map[string]any) {
		processProgramBenchInstance(inst, outputDir, merged, pm)
	})
	pm.PrintReport()
	return nil
}

func processProgramBenchInstance(instance map[string]any, outputDir string, cfg map[string]any, pm *ProgressManager) {
	iid, _ := instance["instance_id"].(string)
	instanceDir := filepath.Join(outputDir, iid)
	trajPath := filepath.Join(instanceDir, iid+".traj.json")
	_ = os.Remove(trajPath)

	pm.OnInstanceStart(iid)
	pm.UpdateInstanceStatus(iid, "Starting environment")

	instCfg := utils.DeepCopyMap(cfg)
	envCfg := utils.DeepCopyMap(mapFrom(instCfg, "environment"))
	imgName, _ := instance["image_name"].(string)
	envCfg["image"] = fmt.Sprintf("%s:%s", imgName, programBenchImageTag)

	model, err := models.NewModel("", mapFrom(instCfg, "model"))
	if err != nil {
		pm.OnUncaughtException(iid, err)
		return
	}
	env, err := environments.NewEnvironment(envCfg, "docker")
	if err != nil {
		pm.OnUncaughtException(iid, err)
		return
	}
	defer env.Close()

	_, _ = env.Execute(core.Action{
		Command: `git config user.name "chisel" && git config user.email "chisel@proton.me"`,
	}, "")

	agentCfg := utils.DeepCopyMap(mapFrom(instCfg, "agent"))
	agentCfg["output_path"] = trajPath
	ag, err := agents.NewAgent(model, env, agentCfg, "default")
	if err != nil {
		pm.OnUncaughtException(iid, err)
		return
	}
	if da, ok := ag.(*agents.DefaultAgent); ok {
		da.OnStep = func(a *agents.DefaultAgent) {
			pm.UpdateInstanceStatus(iid, fmt.Sprintf("Step %3d ($%.2f)", a.NCalls+1, a.Cost))
		}
		da.OnSerialize = stripRawOutputFromTrajectory
	}

	var exitStatus string
	extraInfo := map[string]any{}
	info, runErr := ag.Run("", map[string]any{"instance": instance})
	if runErr != nil {
		exitStatus = fmt.Sprintf("%T", runErr)
		extraInfo["exception_str"] = runErr.Error()
	} else {
		exitStatus, _ = info["exit_status"].(string)
	}

	if cpErr := CopySubmission(env, filepath.Join(instanceDir, "submission.tar.gz"), "/workspace"); cpErr != nil {
		extraInfo["submission_copy_error"] = cpErr.Error()
	}
	extraDict := map[string]any{
		"info":        map[string]any{"exit_status": exitStatus},
		"instance_id": iid,
	}
	for k, v := range extraInfo {
		extraDict["info"].(map[string]any)[k] = v
	}
	_, _ = ag.Save(trajPath, extraDict)
	pm.OnInstanceEnd(iid, exitStatus)
}
