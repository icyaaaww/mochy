package models

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	modelapp "github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/domain"
)

// Old TestModelHandlerThinkingLadder and thinking TestLadder (main-910e189#12):
// absent keeps, null follows the family, a list replaces; bad ladders are
// refused with the old messages.
func TestLadderField(t *testing.T) {
	for _, c := range []struct {
		name, raw string
		set       bool
		levels    []kernel.ThinkingLevel
		err       string
	}{
		{"absent", "", false, nil, ""},
		{"null", "null", true, nil, ""},
		{"list", `["off","low","high"]`, true, []kernel.ThinkingLevel{"off", "low", "high"}, ""},
		{"empty", `[]`, false, nil, "thinking_levels must have 2 to 10 levels"},
		{"one", `["high"]`, false, nil, "thinking_levels must have 2 to 10 levels"},
		{"eleven", `["a","b","c","d","e","f","g","h","i","j","k"]`, false, nil, "thinking_levels must have 2 to 10 levels"},
		{"off later", `["low","off"]`, false, nil, `thinking level "off" must come first`},
		{"repeated", `["low","low"]`, false, nil, `thinking level "low" is repeated`},
		{"auto", `["auto","high"]`, false, nil, `thinking level "auto" is reserved`},
		{"uppercase", `["Low","high"]`, false, nil, `thinking level "Low": use lowercase`},
		{"too long", `["abcdefghijklmnopqrstu","high"]`, false, nil, "use lowercase"},
		// Old thinking.Ladder (main #151): any word, minimal included.
		{"user words", `["off","fast","deep"]`, true, []kernel.ThinkingLevel{"off", "fast", "deep"}, ""},
		{"minimal", `["minimal","low","high"]`, true, []kernel.ThinkingLevel{"minimal", "low", "high"}, ""},
		{"not words", `[1,2]`, false, nil, "thinking_levels must be null or a list of levels"},
		{"not list", `"low"`, false, nil, "thinking_levels must be null or a list of levels"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var raw json.RawMessage
			if c.raw != "" {
				raw = json.RawMessage(c.raw)
			}
			set, levels, err := ladderField(raw)
			if c.err != "" {
				if err == nil || !strings.Contains(err.Error(), c.err) {
					t.Fatalf("err = %v, want %q", err, c.err)
				}
				return
			}
			if err != nil || set != c.set || !slices.Equal(levels, c.levels) {
				t.Fatalf("= %v %v %v", set, levels, err)
			}
		})
	}
}

// A user's ladder has no default, so unset sends nothing (main); nil
// follows the family; both are valid capabilities.
func TestThinkingOf(t *testing.T) {
	for _, c := range []struct {
		key    string
		levels []kernel.ThinkingLevel
	}{
		{"my-model", []kernel.ThinkingLevel{"off", "low"}},
		{"gpt-6-luna", []kernel.ThinkingLevel{"low", "max"}},
		{"gpt-6-luna", nil},
	} {
		got := thinkingOf(c.levels)
		if !slices.Equal(got.Levels, c.levels) || got.Default != "" || got.FollowsFamily() != (c.levels == nil) {
			t.Errorf("thinkingOf(%v) = %+v", c.levels, got)
		}
		caps := modelapp.UndeclaredCaps(c.key, 0)
		caps.Thinking = got
		if _, err := domain.NewCatalogModel("m", domain.OwnerScope("o"), "n", caps); err != nil {
			t.Errorf("%s: %v", c.key, err)
		}
	}
}

// thinking_levels is null while a model follows its family;
// official_thinking_levels is the family's, minimal included, null for none.
func TestLaddersOut(t *testing.T) {
	view := func(key string, levels ...kernel.ThinkingLevel) modelapp.ModelView {
		v := modelapp.ModelView{Key: key, Caps: modelapp.UndeclaredCaps(key, 0)}
		if levels != nil {
			v.Caps.Thinking.Levels = levels
		}
		return v
	}
	for _, c := range []struct {
		name           string
		v              modelapp.ModelView
		user, official []kernel.ThinkingLevel
	}{
		{"family", view("qwen3.8-max"), nil, []kernel.ThinkingLevel{"off", "high"}},
		{"muse", view("muse-wonder"), nil, []kernel.ThinkingLevel{"minimal", "low", "medium", "high", "xhigh", "max"}},
		{"no family", view("m-two"), nil, nil},
		{"user ladder", view("gpt-6-luna", "low", "max"), []kernel.ThinkingLevel{"low", "max"},
			[]kernel.ThinkingLevel{"off", "low", "medium", "high", "xhigh", "max"}},
		{"user ladder, no family", view("mine", "off", "high"), []kernel.ThinkingLevel{"off", "high"}, nil},
		{"user ladder equal to the family's", view("qwen3.8-max", "off", "high"), []kernel.ThinkingLevel{"off", "high"},
			[]kernel.ThinkingLevel{"off", "high"}},
		{"pure image ignores family ladder", modelapp.ModelView{
			Key: "glm-image",
			Caps: domain.Capabilities{
				Modalities: domain.Modalities{In: []domain.Modality{domain.ModalityText}, Out: []domain.Modality{domain.ModalityImage}},
				Thinking:   domain.ThinkingSupport{Levels: []kernel.ThinkingLevel{"low", "high"}},
			},
		}, nil, nil},
	} {
		user, official := laddersOut(c.v.Key, c.v.ReferenceModel, domain.EffectiveCapabilities(c.v.Key, c.v.Caps))
		if !slices.Equal(user, c.user) || (user == nil) != (c.user == nil) ||
			!slices.Equal(official, c.official) || (official == nil) != (c.official == nil) {
			t.Errorf("%s: %v %v", c.name, user, official)
		}
	}
}

// A priority entry names the upstream model id as the old catalog stored
// it, the model's own id included: the old client matches each entry to
// a provider's binding by provider and api_model_id, so an empty one
// matches nothing and the order is lost on the edit form.
func TestPriorityEntryUpstream(t *testing.T) {
	v := modelapp.ModelView{Key: "m1", Priority: domain.Priority{Enabled: true, Order: []domain.BindingRef{
		{Channel: "ch1", Upstream: "m1"}, {Channel: "ch2", Upstream: "m1-fast"}}}}
	k := keys{byID: map[domain.ChannelID]string{"ch1": "p1", "ch2": "p2"}}
	got := modelOutOf(v, 0, k).ProviderPriority
	if len(got) != 2 || got[0] != (priorityEntry{ProviderID: "p1", APIModelID: "m1"}) ||
		got[1] != (priorityEntry{ProviderID: "p2", APIModelID: "m1-fast"}) {
		t.Fatalf("priority %+v", got)
	}
}
