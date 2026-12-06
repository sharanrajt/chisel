package extra

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"chisel/internal/config"
)

const setupHelp = `To get started, we need to set up your global config file.
You can edit it manually or use 'chisel-extra config set' or 'chisel-extra config edit'.

Popular models and required API keys:
  anthropic/claude-opus-4-6-20260205 (ANTHROPIC_API_KEY)
  openai/gpt-5-mini                  (OPENAI_API_KEY)
  openrouter/anthropic/claude-sonnet-4-5 (OPENROUTER_API_KEY)
  gemini/gemini-2.5-pro              (GEMINI_API_KEY)

You can leave any setting blank to skip it.`

// ConfigureIfFirstTime runs interactive setup on first launch when stdin is a TTY.
func ConfigureIfFirstTime() {
	if os.Getenv("CHISEL_CONFIGURED") != "" {
		return
	}
	info, err := os.Stdin.Stat()
	if err != nil || (info.Mode()&os.ModeCharDevice) == 0 {
		return
	}
	fmt.Println(strings.Repeat("-", 60))
	_ = RunConfigSetup()
	fmt.Println(strings.Repeat("-", 60))
}

func RunConfigCmd(args []string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" {
		cfgFile, _ := config.GlobalConfigFile()
		fmt.Printf("Manage the global config file (%s).\n\nSubcommands:\n  setup\n  set [KEY] [VALUE]\n  unset [KEY]\n  edit\n", cfgFile)
		return nil
	}
	switch args[0] {
	case "setup":
		return RunConfigSetup()
	case "set":
		return runConfigSet(args[1:])
	case "unset":
		return runConfigUnset(args[1:])
	case "edit":
		return runConfigEdit()
	default:
		return fmt.Errorf("unknown config subcommand %q (expected setup, set, unset, edit)", args[0])
	}
}

func RunConfigSetup() error {
	cfgFile, err := config.GlobalConfigFile()
	if err != nil {
		return err
	}
	fmt.Println(setupHelp)
	fmt.Printf("Config file: %s\n\n", cfgFile)

	reader := bufio.NewReader(os.Stdin)
	defModel := os.Getenv("CHISEL_MODEL_NAME")
	fmt.Printf("Enter your default model [%s]: ", defModel)
	modelIn, _ := reader.ReadString('\n')
	modelIn = strings.TrimSpace(modelIn)
	if modelIn == "" {
		modelIn = defModel
	}
	if modelIn != "" {
		if err := config.SetDotEnvKey(cfgFile, "CHISEL_MODEL_NAME", modelIn); err != nil {
			return err
		}
	}

	fmt.Print("Enter your API key name (e.g., OPENROUTER_API_KEY or ANTHROPIC_API_KEY): ")
	keyName, _ := reader.ReadString('\n')
	keyName = strings.TrimSpace(keyName)
	if keyName != "" {
		fmt.Printf("Enter your API key value for %s: ", keyName)
		keyVal, _ := reader.ReadString('\n')
		keyVal = strings.TrimSpace(keyVal)
		if keyVal != "" {
			if err := config.SetDotEnvKey(cfgFile, keyName, keyVal); err != nil {
				return err
			}
		}
	}

	if err := config.SetDotEnvKey(cfgFile, "CHISEL_CONFIGURED", "true"); err != nil {
		return err
	}
	_ = config.LoadDotEnv(cfgFile, true)
	fmt.Println("\nConfig finished. Revisit anytime with: chisel-extra config setup")
	return nil
}

func runConfigSet(args []string) error {
	cfgFile, err := config.GlobalConfigFile()
	if err != nil {
		return err
	}
	reader := bufio.NewReader(os.Stdin)
	var key, val string
	if len(args) >= 1 {
		key = args[0]
	} else {
		fmt.Print("Enter the key to set: ")
		key, _ = reader.ReadString('\n')
		key = strings.TrimSpace(key)
	}
	if len(args) >= 2 {
		val = args[1]
	} else {
		fmt.Printf("Enter the value for %s: ", key)
		val, _ = reader.ReadString('\n')
		val = strings.TrimSpace(val)
	}
	if err := config.SetDotEnvKey(cfgFile, key, val); err != nil {
		return err
	}
	return config.LoadDotEnv(cfgFile, true)
}

func runConfigUnset(args []string) error {
	cfgFile, err := config.GlobalConfigFile()
	if err != nil {
		return err
	}
	var key string
	if len(args) >= 1 {
		key = args[0]
	} else {
		reader := bufio.NewReader(os.Stdin)
		fmt.Print("Enter the key to unset: ")
		key, _ = reader.ReadString('\n')
		key = strings.TrimSpace(key)
	}
	if err := config.UnsetDotEnvKey(cfgFile, key); err != nil {
		return err
	}
	return config.LoadDotEnv(cfgFile, true)
}

func runConfigEdit() error {
	cfgFile, err := config.GlobalConfigFile()
	if err != nil {
		return err
	}
	editor := os.Getenv("EDITOR")
	if editor == "" {
		editor = "nano"
	}
	cmd := exec.Command(editor, cfgFile)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	return config.LoadDotEnv(cfgFile, true)
}
