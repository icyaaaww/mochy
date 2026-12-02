package main

import (
	"fmt"

	memorydomain "github.com/mochyai/mochy/internal/memory/domain"
)

// memoriesSection is the deploy config's memories block, the old one.
// state_dir is still accepted: the old phase-2 workspace lived there, and
// consolidation now works on the memory root without a local directory.
type memoriesSection struct {
	Enabled                        *bool   `yaml:"enabled"`
	GenerateMemories               *bool   `yaml:"generate_memories"`
	UseMemories                    *bool   `yaml:"use_memories"`
	DedicatedTools                 *bool   `yaml:"dedicated_tools"`
	DisableOnExternalContext       *bool   `yaml:"disable_on_external_context"`
	VectorPreRecall                *bool   `yaml:"vector_pre_recall"`
	MaxRolloutsPerStartup          *int    `yaml:"max_rollouts_per_startup"`
	MaxRolloutAgeDays              *int    `yaml:"max_rollout_age_days"`
	MinRolloutIdleHours            *int    `yaml:"min_rollout_idle_hours"`
	MinRateLimitRemainingPercent   *int    `yaml:"min_rate_limit_remaining_percent"`
	MaxRawMemoriesForConsolidation *int    `yaml:"max_raw_memories_for_consolidation"`
	MaxUnusedDays                  *int    `yaml:"max_unused_days"`
	ExtractModel                   *string `yaml:"extract_model"`
	ConsolidationModel             *string `yaml:"consolidation_model"`
	StateDir                       string  `yaml:"state_dir"`
}

// loadMemory is the memories block of the deploy config at path over
// upstream's defaults, with its bounds applied; no file is memory off.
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
	set(&cfg.DedicatedTools, m.DedicatedTools)
	set(&cfg.DisableOnExternalContext, m.DisableOnExternalContext)
	set(&cfg.VectorPreRecall, m.VectorPreRecall)
	set(&cfg.MaxRolloutsPerStartup, m.MaxRolloutsPerStartup)
	set(&cfg.MaxRolloutAgeDays, m.MaxRolloutAgeDays)
	set(&cfg.MinRolloutIdleHours, m.MinRolloutIdleHours)
	set(&cfg.MinRateLimitRemainingPercent, m.MinRateLimitRemainingPercent)
	set(&cfg.MaxRawMemoriesForConsolidation, m.MaxRawMemoriesForConsolidation)
	set(&cfg.MaxUnusedDays, m.MaxUnusedDays)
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
