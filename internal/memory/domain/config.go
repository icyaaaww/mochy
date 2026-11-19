// Package domain is Codex memory v2 (openai/codex@6ae8b8aa7c608730d4315d59c5c081897ae02780,
// Apache-2.0, LICENSE.codex) as pure rules: the five templates and two
// extension blocks verbatim, extraction evidence and its budgets, secret
// redaction, the stage-1 output contract, the summary check, the memory
// files and tools over a Files store, the consolidation workspace and its
// diff, and the deployment configuration with upstream's defaults.
package domain

import "time"

// The memory root and its fixed layout, relative to the owner's cloud
// space; the read path names it under /cloud.
const (
	CloudRoot        = ".agents/memories"
	SummaryFile      = "memory_summary.md"
	NotesDir         = "extensions/ad_hoc/notes"
	InstructionsFile = "extensions/ad_hoc/instructions.md"
	DiffFile         = "phase2_workspace_diff.md"
	// SuccessCooldown paces consolidations after one that produced
	// content; RetryDelay is the wait after one out of retries.
	SuccessCooldown    = 6 * time.Hour
	RetryDelay         = time.Hour
	ScanLimit          = 5000
	PruneBatchSize     = 200
	ReadinessThreshold = 20
)

// Config keeps upstream's defaults. Enabled is the deployment switch;
// GenerateMemories selects new sessions' eligibility, not whether old ones
// run.
type Config struct {
	Enabled                        bool
	GenerateMemories               bool
	UseMemories                    bool
	DedicatedTools                 bool
	DisableOnExternalContext       bool
	MaxRolloutsPerStartup          int
	MaxRolloutAgeDays              int
	MinRolloutIdleHours            int
	MinRateLimitRemainingPercent   int
	MaxRawMemoriesForConsolidation int
	MaxUnusedDays                  int
	ExtractModel                   string
	ConsolidationModel             string
}

// DefaultConfig is upstream's configuration with memory off.
func DefaultConfig() Config {
	return Config{GenerateMemories: true, UseMemories: true, MaxRolloutsPerStartup: 2,
		MaxRolloutAgeDays: 10, MinRolloutIdleHours: 6, MinRateLimitRemainingPercent: 25,
		MaxRawMemoriesForConsolidation: 256, MaxUnusedDays: 30}
}

// Normalize applies upstream's fixed bounds after decoding.
func (c *Config) Normalize() {
	c.MaxRawMemoriesForConsolidation = min(max(c.MaxRawMemoriesForConsolidation, 1), 4096)
	c.MaxUnusedDays = min(max(c.MaxUnusedDays, 0), 365)
	c.MaxRolloutAgeDays = min(max(c.MaxRolloutAgeDays, 0), 90)
	c.MaxRolloutsPerStartup = min(max(c.MaxRolloutsPerStartup, 1), 128)
	c.MinRolloutIdleHours = min(max(c.MinRolloutIdleHours, 1), 48)
	c.MinRateLimitRemainingPercent = min(max(c.MinRateLimitRemainingPercent, 0), 100)
}
