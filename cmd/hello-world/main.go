package main

import (
	"flag"
	"fmt"
	"os"

	"chisel/internal/agents"
	"chisel/internal/config"
	"chisel/internal/environments"
	"chisel/internal/models"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	var task, modelName string
	fs := flag.NewFlagSet("hello-world", flag.ContinueOnError)
	fs.StringVar(&task, "t", "", "Task/problem statement")
	fs.StringVar(&task, "task", "", "Task/problem statement")
	fs.StringVar(&modelName, "m", os.Getenv("CHISEL_MODEL_NAME"), "Model name")
	fs.StringVar(&modelName, "model", os.Getenv("CHISEL_MODEL_NAME"), "Model name")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if task == "" {
		return fmt.Errorf("-t/--task is required")
	}

	cfg, err := config.GetConfigFromSpec("default.yaml")
	if err != nil {
		return err
	}
	modelCfg, _ := cfg["model"].(map[string]any)
	model, err := models.NewModel(modelName, modelCfg)
	if err != nil {
		return err
	}
	envCfg, _ := cfg["environment"].(map[string]any)
	env, err := environments.NewEnvironment(envCfg, "local")
	if err != nil {
		return err
	}
	defer env.Close()

	agentCfg, _ := cfg["agent"].(map[string]any)
	ag, err := agents.NewAgent(model, env, agentCfg, "default")
	if err != nil {
		return err
	}
	_, err = ag.Run(task, nil)
	return err
}
