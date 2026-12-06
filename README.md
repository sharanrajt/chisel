<p align="center">
  <img src="assets/logo.png" alt="chisel logo" width="140" />
</p>

<h1 align="center">chisel</h1>

<p align="center">
  A small, dependency-light Go software-engineering agent harness, inspired by
  <a href="https://github.com/SWE-agent/mini-swe-agent">mini-swe-agent</a>.
</p>

`chisel` is inspired by [mini-swe-agent](https://github.com/SWE-agent/mini-swe-agent)
and reimagines its minimal **software-engineering agent harness** in Go. It runs
a language model in a loop where the model proposes shell commands, the harness
executes them in a workspace, and the command output is fed back to the model
until the task is solved, a limit is reached, or the user stops the run.

It is designed for both interactive use and automated evaluation. The included
benchmark runners target **SWE-bench** and **ProgramBench**, and the trajectory
format uses the `chisel-1.1` schema.

## What it does

At its core, the project implements this loop:

```text
task + system prompt
        |
        v
   model query  --->  assistant message containing bash tool call(s)
        ^                              |
        |                              v
        |                     environment executes command(s)
        |                              |
        +------ observation <----------+
             (stdout, stderr, return code, exceptions)
```

The agent stops when the model runs `echo COMPLETE_TASK_AND_SUBMIT_FINAL_OUTPUT`.
That command is detected by the environment and treated as a submission. The
agent can also stop because of a step limit, cost limit, wall-clock limit,
format-error limit, or an uncaught error.

## Main components

### Entry points (`cmd/`)

| Command | Purpose |
| --- | --- |
| `cmd/chisel` | Main interactive/evaluation agent CLI. Accepts a task, model, agent, environment, limits, config overrides, and output path. |
| `cmd/chisel-extra` | Utility CLI for configuration, trajectory inspection, and batch benchmarks. |
| `cmd/hello-world` | Minimal example of wiring a model, local environment, and default agent together. |

### Core contracts (`internal/core`)

The package defines the abstractions used throughout the program:

- `Model` — sends messages to an LLM and formats observations.
- `Environment` — executes bash-like actions and reports output/return code.
- `Agent` — owns the conversation and the model/environment loop.
- `Message`, `Action`, `ExecOutput`, and `ToolCall` — the shared data model.
- Typed flow errors such as `SubmittedError`, `LimitsExceededError`,
  `TimeExceededError`, `FormatError`, and `UserInterruptionError`.

Keeping these contracts small makes model backends, sandboxes, and agent styles
independently replaceable.

### Agents (`internal/agents`)

- **`default`** (`DefaultAgent`) — the autonomous loop used by benchmarks. It
  renders system/instance prompt templates, queries the model, executes tool
  calls, appends observations, tracks step/cost/time limits, and writes a JSON
  trajectory.
- **`interactive`** (`InteractiveAgent`) — wraps the default agent with terminal
  interaction. It supports three modes:
  - `confirm` — ask before executing model-proposed commands (default);
  - `yolo` — execute without confirmation;
  - `human` — the user supplies the shell command.

  The interactive agent also supports slash commands (`/y`, `/c`, `/u`, `/m`,
  `/h`), action whitelisting, Ctrl-C interruption, and an optional confirmation
  when the model wants to finish.

Prompts are Go `text/template` strings and are rendered strictly: missing
template values are errors. Templates can access task data, model and environment
metadata, cost, step count, elapsed time, and benchmark instance fields.

### Models (`internal/models`)

The model layer talks directly to HTTP APIs and has no vendor SDK dependency.
Selection is done through `model_class` in configuration:

- `openai_compat` / `litellm` — OpenAI-compatible chat-completions endpoints;
- `openai_compat_textbased` / `litellm_textbased` — parse commands from text
  using `action_regex` instead of native tool calls;
- `openai_compat_response` / `litellm_response` — OpenAI Responses-style APIs;
- `openrouter`, `openrouter_textbased`, `openrouter_response`;
- `portkey`, `portkey_response`;
- `requesty`;
- `roulette` — randomly choose among configured sub-models on every query;
- `interleaving` — deterministically cycle through sub-models;
- `deterministic` — scripted responses, useful for tests.

The OpenAI-compatible implementation includes retries, provider defaults, usage
and cost extraction, token/cost statistics, multimodal content expansion,
Anthropic-style cache-control markers, and thinking-block reordering. Model
credentials are normally supplied through environment variables such as
`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `GEMINI_API_KEY`, `OPENROUTER_API_KEY`, or
`CHISEL_API_KEY`.

The model name can be supplied by `-m`, the config file, or `CHISEL_MODEL_NAME`.

### Environments (`internal/environments`)

An environment is the sandbox in which proposed commands run:

- `local` — run in the current machine's shell (configurable cwd, env, timeout);
- `docker` — start a detached container and execute through `docker exec`;
- `singularity`;
- `bubblewrap` — Linux sandboxing through `bwrap`;
- `contree` — remote ConTree containers over an HTTP API;
- `swerex_docker` and `swerex_modal` — SWE-bench remote execution backends.

All environments run with a timeout and detect the completion sentinel. Docker
environments are cleaned up when closed.

### Configuration (`internal/config`)

Built-in YAML files are embedded into the binary and can also be overridden from
disk. The shipped configs include:

- `chisel.yaml`, `chisel_textbased.yaml`, `default.yaml`;
- `benchmarks/swebench.yaml` and variants (`swebench_xml.yaml`,
  `swebench_backticks.yaml`, `swebench_modal.yaml`);
- `benchmarks/programbench.yaml`.

Configs are composed by recursively merging multiple specification layers:

```text
built-in / file config(s)  ->  later config specs  ->  CLI overrides
```

Each `-c/--config` value may be:

- a YAML file path;
- the name of a built-in config, e.g. `swebench.yaml`;
- an inline override, e.g. `-c agent.cost_limit=2.0` or
  `-c model.model_name=gpt-5-mini`.

Global credentials and defaults live in a `.env` file in the platform config
directory (for example, `~/Library/Application Support/chisel/.env` on
macOS). Override the directory with `CHISEL_GLOBAL_CONFIG_DIR`.

### Trajectories and inspection

Every run can serialize a trajectory containing messages, model/environment
configuration, model statistics, exit status, and submission. The inspector in
`chisel-extra inspect` browses `*.traj.json` files step by step and can display
reasoning content.

## Benchmarks

### SWE-bench

`chisel-extra swebench` loads instances from a local JSON/JSONL file or the
Hugging Face datasets server. Supported built-in aliases include `lite`,
`verified`, `full`, `multimodal`, `multilingual`, `smith`, and `rebench`.
Each instance starts its own environment, runs the default agent against the
problem statement, writes a trajectory, and adds the model patch to
`preds.json` in the output directory. Batch runs support filtering, slicing,
shuffling, parallel workers, and resuming without redoing completed instances.

`chisel-extra swebench-single` runs one instance by ID or sorted index and is
handy for debugging.

### ProgramBench

`chisel-extra programbench` runs ProgramBench instances: the agent must recreate
a program from its observable behavior and documentation, then produce a
`compile.sh` and a resulting `./executable`. Successful workspaces are archived
as `submission.tar.gz`. The runner supports the same filtering, slicing,
parallelism, progress reporting, and resume behavior as the SWE-bench runner.

## Quick start

Requirements: Go 1.25+ and, for non-local environments, the corresponding
container/runtime tooling.

```bash
# Build and test
go build ./...
go test ./...

# Configure a default model and API key
go run ./cmd/chisel-extra config setup

# Or set credentials directly in the global .env file
go run ./cmd/chisel-extra config set OPENAI_API_KEY sk-...
go run ./cmd/chisel-extra config set CHISEL_MODEL_NAME gpt-5-mini
```

Run an interactive task against the local machine:

```bash
go run ./cmd/chisel -t "List the files in this repository and explain its layout"
```

Run without command confirmation, against a model selected on the CLI:

```bash
go run ./cmd/chisel \
  -m openrouter/anthropic/claude-sonnet-4-5 \
  -c agent.mode=yolo \
  -c environment.timeout=60 \
  -t "Find and fix the failing test"
```

Run a SWE-bench subset in a Docker sandbox:

```bash
go run ./cmd/chisel-extra swebench \
  --subset lite --split dev --slice 0:10 \
  -m openrouter/anthropic/claude-sonnet-4-5 \
  --workers 2 \
  --output swebench_results
```

Run one SWE-bench instance interactively:

```bash
go run ./cmd/chisel-extra swebench-single --subset lite --split dev --instance 0
```

Inspect saved trajectories:

```bash
go run ./cmd/chisel-extra inspect swebench_results
```

## Repository layout

```text
cmd/
  chisel/               main agent CLI
  chisel-extra/         config, inspector, benchmark commands
  hello-world/          minimal wiring example
internal/
  agents/               default and interactive agent loops
  benchmarks/           SWE-bench and ProgramBench runners/progress tracking
  config/               config loading, embedded YAML, .env management
  core/                 shared interfaces, messages, and typed errors
  environments/         local/container/remote command executors
  extra/                config command and trajectory inspector
  models/               OpenAI-compatible, OpenRouter, roulette, etc.
  utils/                recursive merging, templates, serialization
```

## Design notes and limitations

- This is intentionally a compact harness: the abstraction boundaries are more
  important than broad framework coverage.
- Cost tracking depends on provider usage data and model pricing; providers that
  do not return costs may need explicit configuration.
- Remote and container environments require their respective tools/credentials.
- The model is expected to emit valid bash tool calls (or text matching the
  configured `action_regex`); malformed responses are reported back to the model
  as format-error messages rather than crashing the run.
- The submission sentinel must be the first non-whitespace line of a successful
  command's output. Only output after that line is stored as the submission.
