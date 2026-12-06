package config

import (
	"bufio"
	"embed"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

//go:embed *.yaml benchmarks/*.yaml
var builtinConfigs embed.FS

// GlobalConfigDir returns the config directory (CHISEL_GLOBAL_CONFIG_DIR or OS config dir).
func GlobalConfigDir() (string, error) {
	if envDir := os.Getenv("CHISEL_GLOBAL_CONFIG_DIR"); envDir != "" {
		return envDir, os.MkdirAll(envDir, 0o755)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(base, "chisel")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	return dir, nil
}

// GlobalConfigFile returns the path to the global .env file.
func GlobalConfigFile() (string, error) {
	dir, err := GlobalConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, ".env"), nil
}

// LoadDotEnv loads KEY=VALUE pairs from path into the process environment.
// When override is false, existing environment variables are preserved.
func LoadDotEnv(path string, override ...bool) error {
	doOverride := len(override) > 0 && override[0]
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.Trim(strings.TrimSpace(v), `"'`)
		if doOverride || os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
	return scanner.Err()
}

// SetDotEnvKey writes or updates key=value in the .env file and sets it in the current process.
func SetDotEnvKey(path, key, value string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	lines, err := readDotEnvLines(path)
	if err != nil {
		return err
	}
	formatted := fmt.Sprintf("%s=%q", key, value)
	replaced := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if k, _, ok := strings.Cut(trimmed, "="); ok && strings.TrimSpace(k) == key {
			lines[i] = formatted
			replaced = true
			break
		}
	}
	if !replaced {
		lines = append(lines, formatted)
	}
	content := strings.Join(lines, "\n")
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Setenv(key, value)
}

// UnsetDotEnvKey removes key from the .env file and unsets it from the current process.
func UnsetDotEnvKey(path, key string) error {
	lines, err := readDotEnvLines(path)
	if err != nil {
		return err
	}
	filtered := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if k, _, ok := strings.Cut(trimmed, "="); ok && strings.TrimSpace(k) == key {
			continue
		}
		filtered = append(filtered, line)
	}
	content := strings.Join(filtered, "\n")
	if content != "" && !strings.HasSuffix(content, "\n") {
		content += "\n"
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		return err
	}
	return os.Unsetenv(key)
}

func readDotEnvLines(path string) ([]string, error) {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimRight(string(raw), "\r\n")
	if trimmed == "" {
		return nil, nil
	}
	return strings.Split(trimmed, "\n"), nil
}

// GetConfigFromSpec loads a YAML config file, embedded builtin (e.g. "chisel", "swebench"),
// or a key.subkey=value override into a nested map[string]any.
func GetConfigFromSpec(spec string) (map[string]any, error) {
	if strings.Contains(spec, "=") {
		return keyValueSpecToMap(spec)
	}

	raw, err := readConfigBytes(spec)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	if err := yaml.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("parse yaml %q: %w", spec, err)
	}
	if out == nil {
		out = make(map[string]any)
	}
	return out, nil
}

func readConfigBytes(spec string) ([]byte, error) {
	name := spec
	if filepath.Ext(name) != ".yaml" {
		name += ".yaml"
	}
	diskCandidates := []string{name}
	if envDir := os.Getenv("CHISEL_CONFIG_DIR"); envDir != "" {
		diskCandidates = append(diskCandidates, filepath.Join(envDir, name))
	}
	for _, p := range diskCandidates {
		if data, err := os.ReadFile(p); err == nil {
			return data, nil
		}
	}

	slashName := filepath.ToSlash(name)
	embedCandidates := []string{
		slashName,
		"benchmarks/" + slashName,
		"extra/" + slashName,
	}
	for _, ep := range embedCandidates {
		if data, err := builtinConfigs.ReadFile(ep); err == nil {
			return data, nil
		}
	}
	return nil, fmt.Errorf("could not find config file for %q (tried %v and embedded %v)", spec, diskCandidates, embedCandidates)
}

func keyValueSpecToMap(spec string) (map[string]any, error) {
	key, rawVal, _ := strings.Cut(spec, "=")
	var val any = rawVal
	var parsed any
	if err := json.Unmarshal([]byte(rawVal), &parsed); err == nil {
		val = parsed
	}
	parts := strings.Split(key, ".")
	for _, p := range parts {
		if p == "" {
			return nil, fmt.Errorf("invalid config spec %q: empty key segment", spec)
		}
	}
	root := make(map[string]any)
	cur := root
	for _, p := range parts[:len(parts)-1] {
		next := make(map[string]any)
		cur[p] = next
		cur = next
	}
	cur[parts[len(parts)-1]] = val
	return root, nil
}
