package app_test

import (
	"slices"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// main-910e189#10: a model without declared capabilities stores no ladder
// and offers its family's, by its catalog id, with no default (unset sends
// nothing); one of no family offers none (#11).
func TestUndeclaredThinkingFollowsFamily(t *testing.T) {
	runCompat(t, deployWith(nil, nil), func(t *testing.T, e *compatEnv) {
		ctx, o := t.Context(), newOwner()
		scope := domain.OwnerScope(o)
		for _, c := range []struct {
			key    string
			levels []kernel.ThinkingLevel
		}{
			{"gpt-6-luna", []kernel.ThinkingLevel{"off", "low", "medium", "high", "xhigh", "max"}},
			{"kimi-k3.1-pro", []kernel.ThinkingLevel{"low", "high", "max"}},
			{"qwen4-max", []kernel.ThinkingLevel{"off", "high"}},
		} {
			v, err := e.settings.ModelByKey(ctx, o, c.key)
			got := domain.EffectiveThinking(v.Key, v.Caps.Thinking)
			if err != nil || !v.Caps.Thinking.FollowsFamily() || !slices.Equal(got.Levels, c.levels) || got.Default != "" {
				t.Errorf("builtin %s: %+v %v", c.key, v.Caps.Thinking, err)
			}
		}
		for _, c := range []struct {
			key    string
			levels []kernel.ThinkingLevel
		}{
			{"deepseek-ai/deepseek-v4-pro", []kernel.ThinkingLevel{"off", "low", "high", "max"}},
			{"ernie-5", nil},
		} {
			v, err := e.catalog.CreateModel(ctx, app.CreateModelInput{Scope: scope, Key: c.key, Name: c.key})
			if err != nil || !v.Caps.Thinking.FollowsFamily() || !slices.Equal(domain.EffectiveThinking(c.key, v.Caps.Thinking).Levels, c.levels) {
				t.Errorf("created %s: %+v %v", c.key, v.Caps.Thinking, err)
			}
		}
	})
}

// main-910e189#20: a reset puts a default model's levels back to its
// family's and keeps a routed model of the user's as it was.
func TestResetRestoresFamilyThinking(t *testing.T) {
	runCompat(t, deployWith(nil, nil), func(t *testing.T, e *compatEnv) {
		ctx, o := t.Context(), newOwner()
		scope := domain.OwnerScope(o)
		own := createChannel(t, e, o, "mine", server)
		luna, err := e.settings.ModelByKey(ctx, o, "gpt-6-luna")
		if err != nil {
			t.Fatal(err)
		}
		lunaCaps := luna.Caps
		lunaCaps.Thinking = domain.ThinkingSupport{Levels: []kernel.ThinkingLevel{"low", "max"}, Default: "low"}
		if _, err := e.catalog.UpdateModel(ctx, app.UpdateModelInput{Scope: scope, ID: luna.ID, Version: luna.Version,
			Caps: &lunaCaps}); err != nil {
			t.Fatal(err)
		}
		mine, err := e.catalog.CreateModel(ctx, app.CreateModelInput{Scope: scope, Key: "mine", Name: "mine"})
		if err != nil {
			t.Fatal(err)
		}
		mineCaps := mine.Caps
		mineCaps.Thinking = domain.ThinkingSupport{Levels: []kernel.ThinkingLevel{"off", "high"}, Default: "off"}
		if mine, err = e.catalog.UpdateModel(ctx, app.UpdateModelInput{Scope: scope, ID: mine.ID, Version: mine.Version,
			Caps: &mineCaps}); err != nil {
			t.Fatal(err)
		}
		bind(t, e, o, mine, own.ID, "m")
		if err := e.settings.ResetCatalog(ctx, o); err != nil {
			t.Fatal(err)
		}
		luna, _ = e.settings.ModelByKey(ctx, o, "gpt-6-luna")
		if !luna.Caps.Thinking.FollowsFamily() {
			t.Errorf("luna after reset %+v", luna.Caps.Thinking)
		}
		got, err := e.settings.ModelByKey(ctx, o, "mine")
		if err != nil || !slices.Equal(got.Caps.Thinking.Levels, mineCaps.Thinking.Levels) {
			t.Errorf("mine after reset %+v %v", got.Caps.Thinking, err)
		}
	})
}
