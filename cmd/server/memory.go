package main

import (
	"fmt"

	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
	"gopkg.in/yaml.v3"
)

// memoriesSection is the single deploy-config decoder for the memories block,
// shared by deployFile (startup warnings) and loadMemory (runtime Config).
// Deprecated fields (state_dir, disable_on_external_context, and the seven
// retired pipeline tuning knobs) remain accepted so existing deploy configs
// continue to load cleanly.
type memoriesSection struct {
	Enabled            *bool   `yaml:"enabled"`
	GenerateMemories   *bool   `yaml:"generate_memories"`
	UseMemories        *bool   `yaml:"use_memories"`
	MaxRolloutAgeDays  *int    `yaml:"max_rollout_age_days"`
	ExtractModel       *string `yaml:"extract_model"`
	ConsolidationModel *string `yaml:"consolidation_model"`

	// Deprecated compatibility fields accepted without failing config load.
	DisableOnExternalContext       yaml.Node `yaml:"disable_on_external_context"`
	DedicatedTools                 *bool     `yaml:"dedicated_tools"`
	VectorPreRecall                *bool     `yaml:"vector_pre_recall"`
	MaxRolloutsPerStartup          *int      `yaml:"max_rollouts_per_startup"`
	MinRolloutIdleHours            *int      `yaml:"min_rollout_idle_hours"`
	MinRateLimitRemainingPercent   *int      `yaml:"min_rate_limit_remaining_percent"`
	MaxRawMemoriesForConsolidation *int      `yaml:"max_raw_memories_for_consolidation"`
	MaxUnusedDays                  *int      `yaml:"max_unused_days"`
	StateDir                       string    `yaml:"state_dir"`
}

// loadMemory is the memories block of the deploy config at path over
// the defaults, with its bounds applied; no file is memory off.
func loadMemory(path string) (memorydomain.Config, error) {
	cfg := memorydomain.DefaultConfig()
	if path == "" {
		return cfg, nil
	}
	var f struct {
		Memories memoriesSection `yaml:"memories"`
	}
	if err := readDeploy(path, &f); err != nil {
		return cfg, fmt.Errorf("server: memories: %w", err)
	}
	m := f.Memories
	set(&cfg.Enabled, m.Enabled)
	set(&cfg.GenerateMemories, m.GenerateMemories)
	set(&cfg.UseMemories, m.UseMemories)
	set(&cfg.MaxRolloutAgeDays, m.MaxRolloutAgeDays)
	set(&cfg.ExtractModel, m.ExtractModel)
	set(&cfg.ConsolidationModel, m.ConsolidationModel)
	cfg.Normalize()
	return cfg, nil
}

func set[T any](dst *T, v *T) {
	if v != nil {
		*dst = *v
	}
}
