// Package domain is memory's pure rules: the memory root's layout, topic
// cards and their frontmatter, deterministic summary selection and markerless
// edit classification, token budgets, increment scheduling, and the
// deployment configuration. Extraction evidence and secret redaction keep
// Codex memory's rules (openai/codex@6ae8b8aa7c608730d4315d59c5c081897ae02780,
// Apache-2.0, LICENSE.codex).
package domain

// The memory root, relative to the owner's cloud space, and the files the
// previous release kept there, read when migrating.
const (
	CloudRoot          = ".agents/memories"
	SummaryFile        = "memory_summary.md"
	NotesDir           = "extensions/ad_hoc/notes"
	ScanLimit          = 5000
	ReadinessThreshold = 20
)

// Config holds memory deployment settings. Enabled is the deployment switch;
// GenerateMemories selects new sessions' eligibility. ExtractModel and
// ConsolidationModel, the previous release's memory models, are the
// deployment's default memory model, used when the owner chose none;
// DedicatedTools remains decoded for existing deploy configs.
type Config struct {
	Enabled                        bool
	GenerateMemories               bool
	UseMemories                    bool
	DedicatedTools                 bool
	DisableOnExternalContext       bool
	VectorPreRecall                bool
	MaxRolloutsPerStartup          int
	MaxRolloutAgeDays              int
	MinRolloutIdleHours            int
	MinRateLimitRemainingPercent   int
	MaxRawMemoriesForConsolidation int
	MaxUnusedDays                  int
	ExtractModel                   string
	ConsolidationModel             string
}

// DefaultMemoryModel is the deployment's memory model for owners who chose
// none: the previous release's consolidation model, else its extract model.
func (c Config) DefaultMemoryModel() string {
	if c.ConsolidationModel != "" {
		return c.ConsolidationModel
	}
	return c.ExtractModel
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
