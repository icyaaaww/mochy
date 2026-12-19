package main

import (
	"fmt"
	"slices"

	"github.com/mochyai/mochy/internal/host/domain"
	titlesdomain "github.com/mochyai/mochy/internal/titles/domain"
)

// titlesSection is the titles block of the deploy config. Other holds any
// unrecognized keys so old or future configs still load with a warning.
type titlesSection struct {
	Enabled *bool `yaml:"enabled"`

	Other map[string]any `yaml:",inline"`
}

// titlesOf resolves the titles block of f over the defaults (enabled),
// optionally overridden by --title-summary / MOCHY_TITLE_SUMMARY.
func titlesOf(f *deployFile, override string) (titlesdomain.Config, error) {
	cfg := titlesdomain.DefaultConfig()
	if f != nil {
		set(&cfg.Enabled, f.Titles.Enabled)
	}
	if override != "" {
		enabled, err := titlesdomain.ParseEnabled(override)
		if err != nil {
			return titlesdomain.Config{}, fmt.Errorf("%w: %w", domain.ErrInvalidConfig, err)
		}
		cfg.Enabled = enabled
	}
	return cfg, nil
}

// titlesWarnings names each key of the titles block that is not a setting.
func titlesWarnings(f *deployFile) []string {
	var out []string
	for k, v := range f.Titles.Other {
		if v != nil {
			out = append(out, "titles."+k+" is not a setting; ignored")
		}
	}
	slices.Sort(out)
	return out
}
