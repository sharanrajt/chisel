package benchmarks

import (
	"fmt"
	"os"
	"sync"
	"time"

	"gopkg.in/yaml.v3"

	"chisel/internal/models"
)

// ProgressManager tracks batch benchmark progress and writes YAML exit-status reports.
type ProgressManager struct {
	mu                     sync.Mutex
	total                  int
	completed              int
	startTime              time.Time
	yamlReportPath         string
	statuses               map[string]string
	instancesByExitStatus  map[string][]string
}

func NewProgressManager(total int, yamlReportPath string) *ProgressManager {
	return &ProgressManager{
		total:                 total,
		startTime:             time.Now(),
		yamlReportPath:        yamlReportPath,
		statuses:              make(map[string]string),
		instancesByExitStatus: make(map[string][]string),
	}
}

func (p *ProgressManager) OnInstanceStart(instanceID string) {
	p.mu.Lock()
	p.statuses[instanceID] = "Task initialized"
	p.mu.Unlock()
	fmt.Printf("[start] %s\n", instanceID)
}

func (p *ProgressManager) UpdateInstanceStatus(instanceID, status string) {
	p.mu.Lock()
	p.statuses[instanceID] = status
	p.mu.Unlock()
}

func (p *ProgressManager) OnInstanceEnd(instanceID, exitStatus string) {
	if exitStatus == "" {
		exitStatus = "unknown"
	}
	p.mu.Lock()
	delete(p.statuses, instanceID)
	p.completed++
	p.instancesByExitStatus[exitStatus] = append(p.instancesByExitStatus[exitStatus], instanceID)
	done := p.completed
	total := p.total
	elapsed := time.Since(p.startTime).Round(time.Second)
	p.mu.Unlock()

	fmt.Printf("[done %d/%d | %s | $%.2f] %s -> %s\n", done, total, elapsed, models.GlobalStats.Cost(), instanceID, exitStatus)
	if p.yamlReportPath != "" {
		_ = p.saveYAMLReport()
	}
}

func (p *ProgressManager) OnUncaughtException(instanceID string, err error) {
	p.OnInstanceEnd(instanceID, fmt.Sprintf("Uncaught %T", err))
}

func (p *ProgressManager) PrintReport() {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Println("\n=== Batch Summary ===")
	for status, ids := range p.instancesByExitStatus {
		fmt.Printf("%s: %d\n", status, len(ids))
		for _, id := range ids {
			fmt.Printf("  %s\n", id)
		}
	}
}

func (p *ProgressManager) saveYAMLReport() error {
	p.mu.Lock()
	snapshot := map[string]any{
		"instances_by_exit_status": p.instancesByExitStatus,
	}
	p.mu.Unlock()

	raw, err := yaml.Marshal(snapshot)
	if err != nil {
		return err
	}
	return os.WriteFile(p.yamlReportPath, raw, 0o644)
}
