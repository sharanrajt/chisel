package main

import (
	"fmt"
	"os"

	"chisel/internal/benchmarks"
	"chisel/internal/config"
	"chisel/internal/extra"
)

func main() {
	if cfgFile, err := config.GlobalConfigFile(); err == nil {
		_ = config.LoadDotEnv(cfgFile)
	}

	args := os.Args[1:]
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		printHelp()
		return
	}

	var err error
	switch args[0] {
	case "config":
		err = extra.RunConfigCmd(args[1:])
	case "inspect", "i", "inspector":
		err = extra.RunInspector(args[1:])
	case "swebench":
		err = benchmarks.RunSWEBench(args[1:])
	case "swebench-single":
		err = benchmarks.RunSWEBenchSingle(args[1:])
	case "programbench":
		err = benchmarks.RunProgramBench(args[1:])
	default:
		printHelp()
		os.Exit(1)
	}

	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func printHelp() {
	fmt.Println(`chisel-extra: central entry point for extra chisel commands

Available sub-commands:
  config           Manage the global config file (setup, set, unset, edit)
  inspect / i      Run inspector (browse *.traj.json trajectories)
  swebench         Evaluate on SWE-bench (batch mode)
  swebench-single  Evaluate on SWE-bench (single instance)
  programbench     Run on ProgramBench (batch mode)`)
}
