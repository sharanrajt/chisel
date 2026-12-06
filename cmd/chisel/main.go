package main

import (
	"bufio"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"chisel/internal/agents"
	"chisel/internal/config"
	"chisel/internal/core"
	"chisel/internal/environments"
	"chisel/internal/extra"
	"chisel/internal/models"
	"chisel/internal/utils"
)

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
	parsed, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return err
	}
	f.val = parsed
	f.set = true
	return nil
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	globalCfgFile, err := config.GlobalConfigFile()
	if err == nil {
		_ = config.LoadDotEnv(globalCfgFile)
	}
	extra.ConfigureIfFirstTime()
	if os.Getenv("CHISEL_SILENT_STARTUP") == "" {
		fmt.Printf("chisel version %s\n", core.Version)
		if globalCfgFile != "" {
			fmt.Printf("Loading global config from '%s'\n", globalCfgFile)
		}
	}

	defaultConfigSpec := os.Getenv("CHISEL_CONFIG_PATH")
	if defaultConfigSpec == "" {
		defaultConfigSpec = "chisel.yaml"
	}

	defaultOutput := ""
	if dir, err := config.GlobalConfigDir(); err == nil {
		defaultOutput = filepath.Join(dir, "last_chisel_run.traj.json")
	}

	var (
		modelName       string
		modelClass      string
		agentClass      string
		envClass        string
		task            string
		yolo            bool
		costLimit       optionalFloatFlag
		configSpecs     stringSliceFlag
		outputPath      string
		exitImmediately bool
	)

	fs := flag.NewFlagSet("chisel", flag.ContinueOnError)
	fs.StringVar(&modelName, "m", "", "Model to use")
	fs.StringVar(&modelName, "model", "", "Model to use")
	fs.StringVar(&modelClass, "model-class", "", "Model class (openai_compat, deterministic)")
	fs.StringVar(&agentClass, "agent-class", "", "Agent class (interactive, default)")
	fs.StringVar(&envClass, "environment-class", "", "Environment class (local, docker)")
	fs.StringVar(&task, "t", "", "Task/problem statement")
	fs.StringVar(&task, "task", "", "Task/problem statement")
	fs.BoolVar(&yolo, "y", false, "Run without confirmation")
	fs.BoolVar(&yolo, "yolo", false, "Run without confirmation")
	fs.Var(&costLimit, "l", "Cost limit (0 to disable)")
	fs.Var(&costLimit, "cost-limit", "Cost limit (0 to disable)")
	fs.Var(&configSpecs, "c", "Config file, builtin name, or key.subkey=value (repeatable)")
	fs.Var(&configSpecs, "config", "Config file, builtin name, or key.subkey=value (repeatable)")
	fs.StringVar(&outputPath, "o", defaultOutput, "Output trajectory file")
	fs.StringVar(&outputPath, "output", defaultOutput, "Output trajectory file")
	fs.BoolVar(&exitImmediately, "exit-immediately", false, "Exit immediately when the agent wants to finish")

	if err := fs.Parse(args); err != nil {
		return err
	}

	if len(configSpecs) == 0 {
		configSpecs = []string{defaultConfigSpec}
	}

	fmt.Printf("Building agent config from specs: %v\n", []string(configSpecs))
	configs := make([]map[string]any, 0, len(configSpecs)+1)
	for _, spec := range configSpecs {
		cfgMap, err := config.GetConfigFromSpec(spec)
		if err != nil {
			return err
		}
		configs = append(configs, cfgMap)
	}

	cliOverrides := map[string]any{
		"run": map[string]any{
			"task": unsetIfEmpty(task),
		},
		"agent": map[string]any{
			"agent_class":  unsetIfEmpty(agentClass),
			"mode":         unsetIfFalse(yolo, "yolo"),
			"cost_limit":   unsetIfNotSet(costLimit),
			"confirm_exit": unsetIfFalse(exitImmediately, false),
			"output_path":  unsetIfEmpty(outputPath),
		},
		"model": map[string]any{
			"model_class": unsetIfEmpty(modelClass),
			"model_name":  unsetIfEmpty(modelName),
		},
		"environment": map[string]any{
			"environment_class": unsetIfEmpty(envClass),
		},
	}
	configs = append(configs, cliOverrides)
	merged := utils.RecursiveMerge(configs...)

	runCfg, _ := merged["run"].(map[string]any)
	runTask, _ := runCfg["task"].(string)
	if runTask == "" {
		fmt.Println("What do you want to do? (finish with a single '.' line or Ctrl+D):")
		runTask = readMultilineStdin()
		if strings.TrimSpace(runTask) == "" {
			return fmt.Errorf("empty task")
		}
	}

	modelCfg, _ := merged["model"].(map[string]any)
	model, err := models.NewModel("", modelCfg)
	if err != nil {
		return err
	}

	envCfg, _ := merged["environment"].(map[string]any)
	env, err := environments.NewEnvironment(envCfg, "local")
	if err != nil {
		return err
	}
	defer env.Close()

	agentCfg, _ := merged["agent"].(map[string]any)
	agent, err := agents.NewAgent(model, env, agentCfg, "interactive")
	if err != nil {
		return err
	}

	if _, err := agent.Run(runTask, nil); err != nil {
		return err
	}

	if out, ok := agentCfg["output_path"].(string); ok && out != "" {
		fmt.Printf("Saved trajectory to '%s'\n", out)
	}
	return nil
}

func unsetIfEmpty(s string) any {
	if s == "" {
		return utils.Unset
	}
	return s
}

func unsetIfFalse(b bool, val any) any {
	if !b {
		return utils.Unset
	}
	return val
}

func unsetIfNotSet(f optionalFloatFlag) any {
	if !f.set {
		return utils.Unset
	}
	return f.val
}

func readMultilineStdin() string {
	scanner := bufio.NewScanner(os.Stdin)
	var lines []string
	for scanner.Scan() {
		line := scanner.Text()
		if line == "." {
			break
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}
