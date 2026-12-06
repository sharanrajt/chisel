package benchmarks

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"chisel/internal/agents"
	"chisel/internal/config"
	"chisel/internal/core"
	"chisel/internal/environments"
	"chisel/internal/models"
	"chisel/internal/utils"
)

var DatasetMapping = map[string]string{
	"full":         "princeton-nlp/SWE-Bench",
	"verified":     "princeton-nlp/SWE-Bench_Verified",
	"lite":         "princeton-nlp/SWE-Bench_Lite",
	"multimodal":   "princeton-nlp/SWE-Bench_Multimodal",
	"multilingual": "swe-bench/SWE-Bench_Multilingual",
	"smith":        "SWE-bench/SWE-smith",
	"_test":        "klieret/swe-bench-dummy-test-dataset",
	"rebench":      "nebius/SWE-rebench",
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	*s = append(*s, v)
	return nil
}

type optionalFloatFlag struct {
	set bool
	val float64
}

func (f *optionalFloatFlag) String() string {
	if !f.set {
		return ""
	}
	return strconv.FormatFloat(f.val, 'f', -1, 64)
}

func (f *optionalFloatFlag) Set(v string) error {
	p, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return err
	}
	f.val = p
	f.set = true
	return nil
}

func GetSWEBenchDockerImageName(instance map[string]any) string {
	if img, ok := instance["image_name"].(string); ok && img != "" {
		return img
	}
	if img, ok := instance["docker_image"].(string); ok && img != "" {
		return img
	}
	iid, _ := instance["instance_id"].(string)
	compat := strings.ReplaceAll(iid, "__", "_1776_")
	return strings.ToLower(fmt.Sprintf("docker.io/swebench/sweb.eval.x86_64.%s:latest", compat))
}

func GetSBEnvironment(cfg map[string]any, instance map[string]any) (core.Environment, error) {
	envCfg := utils.DeepCopyMap(mapFrom(cfg, "environment"))
	envClass, _ := envCfg["environment_class"].(string)
	if envClass == "" {
		envClass = "docker"
		envCfg["environment_class"] = envClass
	}
	imageName := GetSWEBenchDockerImageName(instance)
	switch envClass {
	case "docker", "swerex_modal", "swerex_docker":
		envCfg["image"] = imageName
	case "singularity", "contree":
		envCfg["image"] = "docker://" + imageName
	}

	env, err := environments.NewEnvironment(envCfg, envClass)
	if err != nil {
		return nil, err
	}
	if runMap := mapFrom(cfg, "run"); runMap != nil {
		if startupTmpl, ok := runMap["env_startup_command"].(string); ok && startupTmpl != "" {
			cmd, err := utils.RenderTemplate(startupTmpl, instance)
			if err != nil {
				_ = env.Close()
				return nil, fmt.Errorf("render env_startup_command: %w", err)
			}
			out, err := env.Execute(core.Action{Command: cmd}, "")
			if err != nil || out.ReturnCode != 0 {
				_ = env.Close()
				return nil, fmt.Errorf("startup command failed (rc=%d): %v %s", out.ReturnCode, err, out.Output)
			}
		}
	}
	return env, nil
}

func FilterInstances(instances []map[string]any, filterSpec, sliceSpec string, shuffle bool) ([]map[string]any, error) {
	out := append([]map[string]any{}, instances...)
	if shuffle {
		sort.Slice(out, func(i, j int) bool {
			idI, _ := out[i]["instance_id"].(string)
			idJ, _ := out[j]["instance_id"].(string)
			return idI < idJ
		})
		r := rand.New(rand.NewSource(42))
		r.Shuffle(len(out), func(i, j int) { out[i], out[j] = out[j], out[i] })
	}
	if filterSpec != "" {
		re, err := regexp.Compile(filterSpec)
		if err != nil {
			return nil, fmt.Errorf("invalid --filter regex %q: %w", filterSpec, err)
		}
		var filtered []map[string]any
		for _, inst := range out {
			iid, _ := inst["instance_id"].(string)
			if re.MatchString(iid) {
				filtered = append(filtered, inst)
			}
		}
		out = filtered
	}
	if sliceSpec != "" {
		start, end, err := parseSliceSpec(sliceSpec, len(out))
		if err != nil {
			return nil, err
		}
		out = out[start:end]
	}
	return out, nil
}

func parseSliceSpec(spec string, length int) (int, int, error) {
	parts := strings.Split(spec, ":")
	if len(parts) > 2 {
		return 0, 0, fmt.Errorf("unsupported slice spec %q (expected start:end)", spec)
	}
	start := 0
	end := length
	if len(parts) == 1 {
		idx, err := strconv.Atoi(parts[0])
		if err != nil {
			return 0, 0, err
		}
		if idx < 0 {
			idx = length + idx
		}
		return clamp(idx, 0, length), clamp(idx+1, 0, length), nil
	}
	if parts[0] != "" {
		v, err := strconv.Atoi(parts[0])
		if err != nil {
			return 0, 0, err
		}
		if v < 0 {
			v = length + v
		}
		start = clamp(v, 0, length)
	}
	if parts[1] != "" {
		v, err := strconv.Atoi(parts[1])
		if err != nil {
			return 0, 0, err
		}
		if v < 0 {
			v = length + v
		}
		end = clamp(v, 0, length)
	}
	if start > end {
		start = end
	}
	return start, end, nil
}

func clamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

// LoadDatasetInstances loads instances from a local JSON/JSONL file or the HuggingFace datasets server.
func LoadDatasetInstances(subsetOrPath, split string) ([]map[string]any, error) {
	if _, err := os.Stat(subsetOrPath); err == nil {
		return loadLocalJSONDataset(subsetOrPath)
	}
	dataset := subsetOrPath
	if mapped, ok := DatasetMapping[subsetOrPath]; ok {
		dataset = mapped
	}
	return loadHuggingFaceDataset(dataset, split)
}

func loadLocalJSONDataset(path string) ([]map[string]any, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(string(raw))
	if strings.HasPrefix(trimmed, "[") {
		var items []map[string]any
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, err
		}
		return items, nil
	}
	var items []map[string]any
	scanner := bufio.NewScanner(strings.NewReader(trimmed))
	scanner.Buffer(make([]byte, 0, 64*1024), 16*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var item map[string]any
		if err := json.Unmarshal([]byte(line), &item); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, scanner.Err()
}

func loadHuggingFaceDataset(dataset, split string) ([]map[string]any, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	var all []map[string]any
	offset := 0
	const pageSize = 100
	for {
		endpoint := fmt.Sprintf(
			"https://datasets-server.huggingface.co/rows?dataset=%s&config=default&split=%s&offset=%d&length=%d",
			url.QueryEscape(dataset),
			url.QueryEscape(split),
			offset,
			pageSize,
		)
		resp, err := client.Get(endpoint)
		if err != nil {
			return nil, fmt.Errorf("fetch dataset %q: %w", dataset, err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("huggingface datasets-server returned HTTP %d: %s", resp.StatusCode, string(body))
		}
		var parsed struct {
			Rows []struct {
				Row map[string]any `json:"row"`
			} `json:"rows"`
			NumRowsTotal int `json:"num_rows_total"`
		}
		if err := json.Unmarshal(body, &parsed); err != nil {
			return nil, err
		}
		for _, r := range parsed.Rows {
			all = append(all, r.Row)
		}
		offset += len(parsed.Rows)
		if len(parsed.Rows) == 0 || offset >= parsed.NumRowsTotal {
			break
		}
	}
	return all, nil
}

var predsLock sync.Mutex

func updatePredsFile(outputPath, instanceID, modelName, result string) error {
	predsLock.Lock()
	defer predsLock.Unlock()

	data := make(map[string]any)
	if raw, err := os.ReadFile(outputPath); err == nil {
		_ = json.Unmarshal(raw, &data)
	}
	data[instanceID] = map[string]any{
		"model_name_or_path": modelName,
		"instance_id":        instanceID,
		"model_patch":        result,
	}
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(outputPath, raw, 0o644)
}

func removeFromPredsFile(outputPath, instanceID string) {
	predsLock.Lock()
	defer predsLock.Unlock()

	raw, err := os.ReadFile(outputPath)
	if err != nil {
		return
	}
	var data map[string]any
	if json.Unmarshal(raw, &data) != nil {
		return
	}
	if _, ok := data[instanceID]; ok {
		delete(data, instanceID)
		if updated, err := json.MarshalIndent(data, "", "  "); err == nil {
			_ = os.WriteFile(outputPath, updated, 0o644)
		}
	}
}

func RunSWEBench(args []string) error {
	var (
		subset       string
		split        string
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
	fs := flag.NewFlagSet("swebench", flag.ContinueOnError)
	fs.StringVar(&subset, "subset", "lite", "SWE-bench subset or local JSON/JSONL file path")
	fs.StringVar(&split, "split", "dev", "Dataset split")
	fs.StringVar(&sliceSpec, "slice", "", "Slice specification (e.g. 0:5)")
	fs.StringVar(&filterSpec, "filter", "", "Regex filter on instance_id")
	fs.BoolVar(&shuffle, "shuffle", false, "Shuffle instances")
	fs.StringVar(&outputDir, "o", "swebench_results", "Output directory")
	fs.StringVar(&outputDir, "output", "swebench_results", "Output directory")
	fs.IntVar(&workers, "w", 1, "Parallel worker count")
	fs.IntVar(&workers, "workers", 1, "Parallel worker count")
	fs.StringVar(&modelName, "m", "", "Model name")
	fs.StringVar(&modelName, "model", "", "Model name")
	fs.StringVar(&modelClass, "model-class", "", "Model class")
	fs.BoolVar(&redoExisting, "redo-existing", false, "Redo existing instances in preds.json")
	fs.Var(&configSpecs, "c", "Config spec (repeatable)")
	fs.Var(&configSpecs, "config", "Config spec (repeatable)")
	fs.StringVar(&envClass, "environment-class", "", "Environment class")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if len(configSpecs) == 0 {
		configSpecs = []string{"swebench.yaml"}
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return err
	}

	instances, err := LoadDatasetInstances(subset, split)
	if err != nil {
		return err
	}
	instances, err = FilterInstances(instances, filterSpec, sliceSpec, shuffle)
	if err != nil {
		return err
	}

	predsPath := filepath.Join(outputDir, "preds.json")
	if !redoExisting {
		if raw, err := os.ReadFile(predsPath); err == nil {
			var existing map[string]any
			if json.Unmarshal(raw, &existing) == nil && len(existing) > 0 {
				var remaining []map[string]any
				for _, inst := range instances {
					iid, _ := inst["instance_id"].(string)
					if _, done := existing[iid]; !done {
						remaining = append(remaining, inst)
					}
				}
				instances = remaining
			}
		}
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
		processSWEBenchInstance(inst, outputDir, merged, pm)
	})
	pm.PrintReport()
	return nil
}

func processSWEBenchInstance(instance map[string]any, outputDir string, cfg map[string]any, pm *ProgressManager) {
	iid, _ := instance["instance_id"].(string)
	instanceDir := filepath.Join(outputDir, iid)
	predsPath := filepath.Join(outputDir, "preds.json")
	removeFromPredsFile(predsPath, iid)
	trajPath := filepath.Join(instanceDir, iid+".traj.json")
	_ = os.Remove(trajPath)

	pm.OnInstanceStart(iid)
	pm.UpdateInstanceStatus(iid, "Pulling/starting environment")

	model, err := models.NewModel("", mapFrom(cfg, "model"))
	if err != nil {
		pm.OnUncaughtException(iid, err)
		return
	}
	modelName, _ := model.GetTemplateVars()["model_name"].(string)

	env, err := GetSBEnvironment(cfg, instance)
	if err != nil {
		_ = updatePredsFile(predsPath, iid, modelName, "")
		pm.OnUncaughtException(iid, err)
		return
	}
	defer env.Close()

	agentCfgMap := utils.DeepCopyMap(mapFrom(cfg, "agent"))
	agentCfgMap["agent_class"] = "default"
	ag, err := agents.NewAgent(model, env, agentCfgMap, "default")
	if err != nil {
		_ = updatePredsFile(predsPath, iid, modelName, "")
		pm.OnUncaughtException(iid, err)
		return
	}
	if da, ok := ag.(*agents.DefaultAgent); ok {
		da.OnStep = func(a *agents.DefaultAgent) {
			pm.UpdateInstanceStatus(iid, fmt.Sprintf("Step %3d ($%.2f)", a.NCalls+1, a.Cost))
		}
	}

	task, _ := instance["problem_statement"].(string)
	var exitStatus, submission string
	extraInfo := map[string]any{}

	info, runErr := ag.Run(task, nil)
	if runErr != nil {
		exitStatus = fmt.Sprintf("%T", runErr)
		extraInfo["exception_str"] = runErr.Error()
	} else {
		exitStatus, _ = info["exit_status"].(string)
		submission, _ = info["submission"].(string)
	}

	extraDict := map[string]any{
		"info": map[string]any{
			"exit_status": exitStatus,
			"submission":  submission,
		},
		"instance_id": iid,
	}
	for k, v := range extraInfo {
		extraDict["info"].(map[string]any)[k] = v
	}
	_, _ = ag.Save(trajPath, extraDict)
	_ = updatePredsFile(predsPath, iid, modelName, submission)
	pm.OnInstanceEnd(iid, exitStatus)
}

func RunSWEBenchSingle(args []string) error {
	var (
		subset          string
		split           string
		instanceSpec    string
		modelName       string
		modelClass      string
		agentClass      string
		envClass        string
		yolo            bool
		costLimit       optionalFloatFlag
		configSpecs     stringSliceFlag
		exitImmediately bool
		outputPath      string
	)
	defaultOutput := ""
	if dir, err := config.GlobalConfigDir(); err == nil {
		defaultOutput = filepath.Join(dir, "last_swebench_single_run.traj.json")
	}

	fs := flag.NewFlagSet("swebench-single", flag.ContinueOnError)
	fs.StringVar(&subset, "subset", "lite", "SWE-bench subset or local file path")
	fs.StringVar(&split, "split", "dev", "Dataset split")
	fs.StringVar(&instanceSpec, "i", "0", "Instance ID or numeric index")
	fs.StringVar(&instanceSpec, "instance", "0", "Instance ID or numeric index")
	fs.StringVar(&modelName, "m", "", "Model name")
	fs.StringVar(&modelName, "model", "", "Model name")
	fs.StringVar(&modelClass, "model-class", "", "Model class")
	fs.StringVar(&agentClass, "agent-class", "", "Agent class")
	fs.StringVar(&envClass, "environment-class", "", "Environment class")
	fs.BoolVar(&yolo, "y", false, "Run without confirmation")
	fs.BoolVar(&yolo, "yolo", false, "Run without confirmation")
	fs.Var(&costLimit, "l", "Cost limit")
	fs.Var(&costLimit, "cost-limit", "Cost limit")
	fs.Var(&configSpecs, "c", "Config spec (repeatable)")
	fs.Var(&configSpecs, "config", "Config spec (repeatable)")
	fs.BoolVar(&exitImmediately, "exit-immediately", false, "Exit immediately on submit")
	fs.StringVar(&outputPath, "o", defaultOutput, "Output trajectory file")
	fs.StringVar(&outputPath, "output", defaultOutput, "Output trajectory file")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if len(configSpecs) == 0 {
		configSpecs = []string{"swebench.yaml"}
	}

	instances, err := LoadDatasetInstances(subset, split)
	if err != nil {
		return err
	}
	if len(instances) == 0 {
		return fmt.Errorf("dataset %q (%s) returned 0 instances", subset, split)
	}

	var selected map[string]any
	if idx, err := strconv.Atoi(instanceSpec); err == nil {
		sort.Slice(instances, func(i, j int) bool {
			idI, _ := instances[i]["instance_id"].(string)
			idJ, _ := instances[j]["instance_id"].(string)
			return idI < idJ
		})
		if idx < 0 || idx >= len(instances) {
			return fmt.Errorf("instance index %d out of range [0, %d)", idx, len(instances))
		}
		selected = instances[idx]
	} else {
		for _, inst := range instances {
			if iid, _ := inst["instance_id"].(string); iid == instanceSpec {
				selected = inst
				break
			}
		}
		if selected == nil {
			return fmt.Errorf("instance %q not found", instanceSpec)
		}
	}

	var costVal any = utils.Unset
	if costLimit.set {
		costVal = costLimit.val
	}
	var yoloVal any = utils.Unset
	if yolo {
		yoloVal = "yolo"
	}
	var confirmExitVal any = utils.Unset
	if exitImmediately {
		confirmExitVal = false
	}

	merged, err := mergeConfigSpecs(configSpecs, map[string]any{
		"agent": map[string]any{
			"agent_class":  unsetIfEmpty(agentClass),
			"mode":         yoloVal,
			"cost_limit":   costVal,
			"confirm_exit": confirmExitVal,
			"output_path":  unsetIfEmpty(outputPath),
		},
		"model": map[string]any{
			"model_class": unsetIfEmpty(modelClass),
			"model_name":  unsetIfEmpty(modelName),
		},
		"environment": map[string]any{
			"environment_class": unsetIfEmpty(envClass),
		},
	})
	if err != nil {
		return err
	}

	env, err := GetSBEnvironment(merged, selected)
	if err != nil {
		return err
	}
	defer env.Close()

	model, err := models.NewModel("", mapFrom(merged, "model"))
	if err != nil {
		return err
	}
	ag, err := agents.NewAgent(model, env, mapFrom(merged, "agent"), "interactive")
	if err != nil {
		return err
	}

	task, _ := selected["problem_statement"].(string)
	_, err = ag.Run(task, nil)
	return err
}

func mergeConfigSpecs(specs []string, override map[string]any) (map[string]any, error) {
	configs := make([]map[string]any, 0, len(specs)+1)
	for _, s := range specs {
		m, err := config.GetConfigFromSpec(s)
		if err != nil {
			return nil, err
		}
		configs = append(configs, m)
	}
	configs = append(configs, override)
	return utils.RecursiveMerge(configs...), nil
}

func runBatchWorkers(workers int, instances []map[string]any, fn func(map[string]any)) {
	if workers <= 1 {
		for _, inst := range instances {
			fn(inst)
		}
		return
	}
	jobs := make(chan map[string]any, len(instances))
	for _, inst := range instances {
		jobs <- inst
	}
	close(jobs)

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for inst := range jobs {
				fn(inst)
			}
		}()
	}
	wg.Wait()
}

func mapFrom(m map[string]any, key string) map[string]any {
	if m == nil {
		return nil
	}
	sub, _ := m[key].(map[string]any)
	return sub
}

func unsetIfEmpty(s string) any {
	if s == "" {
		return utils.Unset
	}
	return s
}
