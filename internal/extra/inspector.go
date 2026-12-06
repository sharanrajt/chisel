package extra

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"chisel/internal/core"
	"chisel/internal/models"
)

// MessagesToSteps groups trajectory messages into assistant-anchored steps (mirrors _messages_to_steps).
func MessagesToSteps(messages []core.Message) [][]core.Message {
	var steps [][]core.Message
	var current []core.Message
	for _, msg := range messages {
		hasActions := msg.Extra != nil && msg.Extra["actions"] != nil
		if hasActions || msg.Role == "assistant" {
			steps = append(steps, current)
			current = []core.Message{msg}
		} else {
			current = append(current, msg)
		}
	}
	if len(current) > 0 {
		steps = append(steps, current)
	}
	return steps
}

func LoadTrajectoryFiles(target string) ([]string, error) {
	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{target}, nil
	}
	var files []string
	err = filepath.WalkDir(target, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".traj.json") {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	if len(files) == 0 {
		return nil, fmt.Errorf("no *.traj.json files found in %q", target)
	}
	return files, nil
}

func LoadTrajectoryMessages(path string) ([]core.Message, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var obj struct {
		Messages []core.Message `json:"messages"`
	}
	if err := json.Unmarshal(raw, &obj); err == nil && obj.Messages != nil {
		return obj.Messages, nil
	}
	var arr []core.Message
	if err := json.Unmarshal(raw, &arr); err == nil {
		return arr, nil
	}
	return nil, fmt.Errorf("unrecognized trajectory format in %q", path)
}

func RunInspector(args []string) error {
	fsFlags := flag.NewFlagSet("inspect", flag.ContinueOnError)
	showReasoning := fsFlags.Bool("reasoning", true, "Show reasoning content")
	noReasoning := fsFlags.Bool("no-reasoning", false, "Hide reasoning content")
	if err := fsFlags.Parse(args); err != nil {
		return err
	}
	reasoning := *showReasoning && !*noReasoning

	target := "."
	if fsFlags.NArg() > 0 {
		target = fsFlags.Arg(0)
	}
	files, err := LoadTrajectoryFiles(target)
	if err != nil {
		return err
	}

	iTraj := 0
	iStep := 0
	steps, err := loadSteps(files[iTraj])
	if err != nil {
		return err
	}

	reader := bufio.NewReader(os.Stdin)
	for {
		renderStep(files, iTraj, steps, iStep, reasoning)
		fmt.Print("[n/l: next | p/h: prev | 0/$: first/last | L/H: traj+/- | r: reasoning | R: reload | e/E: jless | q: quit] > ")
		line, readErr := reader.ReadString('\n')
		cmd := strings.TrimSpace(line)
		if readErr != nil && cmd == "" {
			return nil
		}
		switch cmd {
		case "q", "quit":
			return nil
		case "n", "l", "":
			if iStep+1 < len(steps) {
				iStep++
			}
		case "p", "h":
			if iStep > 0 {
				iStep--
			}
		case "0":
			iStep = 0
		case "$":
			if len(steps) > 0 {
				iStep = len(steps) - 1
			}
		case "L":
			if iTraj+1 < len(files) {
				iTraj++
				steps, err = loadSteps(files[iTraj])
				if err != nil {
					fmt.Fprintf(os.Stderr, "Error loading %s: %v\n", files[iTraj], err)
				}
				iStep = 0
			}
		case "H":
			if iTraj > 0 {
				iTraj--
				steps, err = loadSteps(files[iTraj])
				if err != nil {
					fmt.Fprintf(os.Stderr, "Error loading %s: %v\n", files[iTraj], err)
				}
				iStep = 0
			}
		case "r":
			reasoning = !reasoning
		case "R":
			steps, err = loadSteps(files[iTraj])
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error reloading %s: %v\n", files[iTraj], err)
			}
			if iStep >= len(steps) && len(steps) > 0 {
				iStep = len(steps) - 1
			}
		case "e":
			if len(steps) > 0 {
				openStepInJless(steps[iStep])
			}
		case "E":
			openFileInJless(files[iTraj])
		}
	}
}

func loadSteps(path string) ([][]core.Message, error) {
	msgs, err := LoadTrajectoryMessages(path)
	if err != nil {
		return nil, err
	}
	return MessagesToSteps(msgs), nil
}

func renderStep(files []string, iTraj int, steps [][]core.Message, iStep int, showReasoning bool) {
	fmt.Println(strings.Repeat("=", 72))
	fmt.Printf("Trajectory %d/%d: %s | Step %d/%d\n", iTraj+1, len(files), filepath.Base(files[iTraj]), iStep+1, len(steps))
	fmt.Println(strings.Repeat("=", 72))
	if len(steps) == 0 {
		fmt.Println("(empty trajectory)")
		return
	}
	for _, msg := range steps[iStep] {
		role := msg.Role
		if role == "" {
			role = "unknown"
		}
		fmt.Printf("\n[%s]\n%s\n", strings.ToUpper(role), strings.ReplaceAll(models.GetContentString(msg), "\x00", ""))
		if showReasoning && strings.EqualFold(role, "assistant") && msg.Extra != nil {
			if reasoning, ok := msg.Extra["reasoning_content"].(string); ok && reasoning != "" {
				fmt.Printf("\n[REASONING]\n%s\n", strings.ReplaceAll(reasoning, "\x00", ""))
			}
		}
	}
}

func openStepInJless(msgs []core.Message) {
	tmp, err := os.CreateTemp("", "chisel-step-*.json")
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	enc := json.NewEncoder(tmp)
	enc.SetIndent("", "  ")
	_ = enc.Encode(msgs)
	_ = tmp.Close()
	openFileInJless(tmp.Name())
}

func openFileInJless(path string) {
	cmd := exec.Command("jless", path)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "jless failed (%v). Install with: brew install jless\n", err)
	}
}
