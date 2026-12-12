package domain

import (
	"regexp"
	"slices"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
)

// Family is a model family: how its vendor's own API takes thinking,
// whatever channel or protocol carries it (old vendors.go). Adapters key
// their wire encoding on Name.
type Family struct {
	Name  string
	match *regexp.Regexp
	// official is the vendor's ladder, least first; off only when the
	// family can stop thinking.
	official []kernel.ThinkingLevel
	// chat is the ladder on Chat Completions where it stops short of the
	// vendor's own API; nil is official.
	chat []kernel.ThinkingLevel
}

// Official is the vendor's ladder as documented.
func (f Family) Official() []kernel.ThinkingLevel { return slices.Clone(f.official) }

// Chat is the family's ladder on Chat Completions.
func (f Family) Chat() []kernel.ThinkingLevel {
	if f.chat == nil {
		return f.Official()
	}
	return slices.Clone(f.chat)
}

// Levels is the family's ladder on format.
func (f Family) Levels(format Format) []kernel.ThinkingLevel {
	if TraitsOf(format).Chat {
		return f.Chat()
	}
	return f.Official()
}

var (
	toggle     = ladder(kernel.ThinkingOff, kernel.ThinkingHigh)
	lowToHigh  = ladder(kernel.ThinkingLow, kernel.ThinkingMedium, kernel.ThinkingHigh)
	lowToMax   = ladder(kernel.ThinkingLow, kernel.ThinkingMedium, kernel.ThinkingHigh, kernel.ThinkingXhigh, kernel.ThinkingMax)
	offToMax   = append(ladder(kernel.ThinkingOff), lowToMax...)
	lowHighMax = ladder(kernel.ThinkingLow, kernel.ThinkingHigh, kernel.ThinkingMax)
)

func ladder(ls ...kernel.ThinkingLevel) []kernel.ThinkingLevel { return ls }

func family(name, pattern string, official []kernel.ThinkingLevel) Family {
	return Family{Name: name, match: regexp.MustCompile(pattern), official: official}
}

// families, first match wins, as main 910e189 documents them (sources in
// its internal/data/provider/vendors.go): claude.*haiku before claude.
var families = []Family{
	family("deepseek", `deepseek`, ladder(kernel.ThinkingOff, kernel.ThinkingLow, kernel.ThinkingHigh, kernel.ThinkingMax)),
	family("glm", `glm`, lowHighMax),
	family("kimi", `kimi`, lowHighMax),
	family("grok", `grok`, ladder(kernel.ThinkingLow, kernel.ThinkingMedium, kernel.ThinkingHigh, kernel.ThinkingXhigh)),
	family("minimax", `minimax`, toggle),
	family("qwen", `qwen`, toggle),
	family("doubao", `doubao`, ladder(kernel.ThinkingOff, kernel.ThinkingLow, kernel.ThinkingMedium, kernel.ThinkingHigh)),
	family("mimo", `mimo`, toggle),
	family("muse", `muse`, append(ladder(kernel.ThinkingMinimal), lowToMax...)),
	family("claude-haiku", `claude.*haiku`, offToMax),
	family("claude", `claude`, lowToMax),
	family("gpt-6-astra", `^gpt-6-astra`, lowToMax),
	family("gpt-6.1-sol", `^gpt-6\.1-sol`, lowToMax),
	// Chat Completions rejects max for Luna.
	{Name: "gpt-6-luna", match: regexp.MustCompile(`^gpt-6-luna`), official: offToMax, chat: offToMax[:len(offToMax)-1]},
	family("openai", `^gpt-6\.[23]-(astra|sol)($|-)`, lowToMax),
	family("openai", `^o[134]|gpt-[567]`, offToMax),
	family("gemini", `^gemini-nano-banana-3($|-)`, ladder(kernel.ThinkingMinimal, kernel.ThinkingMedium, kernel.ThinkingHigh)),
	family("gemini", `^gemini-4-(hydrogen|neon)($|-)`, ladder(kernel.ThinkingLow, kernel.ThinkingMedium, kernel.ThinkingHigh, kernel.ThinkingXhigh)),
	family("gemini", `gemini`, lowToHigh),
}

// Families lists the table in match order.
func Families() []Family { return slices.Clone(families) }

// FamilyOf is the family of the catalog model id, false for none. A
// gateway's "vendor/" prefix is not part of the name.
func FamilyOf(modelID string) (Family, bool) {
	m := strings.ToLower(modelID)
	m = m[strings.LastIndex(m, "/")+1:]
	for _, f := range families {
		if m != "" && f.match.MatchString(m) {
			return f, true
		}
	}
	return Family{}, false
}

// EffectiveThinking is the ladder a model with client key and declared
// thinking t routes with: the user's when declared, else its family's
// ladder as the table is now, with no default (unset sends
// nothing); a model of no family has none.
func EffectiveThinking(key string, t ThinkingSupport) ThinkingSupport {
	if !t.FollowsFamily() {
		return ThinkingSupport{Levels: slices.Clone(t.Levels), Default: t.Default}
	}
	if f, ok := FamilyOf(key); ok {
		return ThinkingSupport{Levels: f.Official()}
	}
	return ThinkingSupport{}
}

// OfficialThinkingFor returns the official thinking ladder for a catalog model
// with key and capabilities caps. Models that do not output text (pure-image
// models) never expose a thinking ladder, eliminating family regex collisions.
func OfficialThinkingFor(key string, caps Capabilities) []kernel.ThinkingLevel {
	if !EffectiveCapabilities(key, caps).OutputsText() {
		return nil
	}
	if f, ok := FamilyOf(key); ok {
		return f.Official()
	}
	return nil
}

// EffectiveThinkingFor is the unified capability-gated thinking ladder helper:
// returns an empty ThinkingSupport whenever the effective capabilities do not
// output text, and otherwise delegates to EffectiveThinking.
func EffectiveThinkingFor(key string, caps Capabilities) ThinkingSupport {
	eff := EffectiveCapabilities(key, caps)
	if !eff.OutputsText() {
		return ThinkingSupport{}
	}
	return EffectiveThinking(key, eff.Thinking)
}

// Nearest is the level of ladder to send for l (old thinking.Level.Within):
// l itself when on it, else the nearest canonical level, the stronger on a
// tie; off is not a degree, so a level that thinks never lands on it. ""
// stays "", and so does a level with nothing near.
func Nearest(l kernel.ThinkingLevel, ladder []kernel.ThinkingLevel) kernel.ThinkingLevel {
	if l == "" || slices.Contains(ladder, l) {
		return l
	}
	want := l.Rank()
	if want < 0 {
		return ""
	}
	var best kernel.ThinkingLevel
	bestDist, bestRank := len(kernel.ThinkingLevels), -1
	for _, s := range ladder {
		r := s.Rank()
		if r < 0 || s == kernel.ThinkingOff && l != kernel.ThinkingOff {
			continue
		}
		dist := max(r-want, want-r)
		if dist < bestDist || dist == bestDist && r > bestRank {
			best, bestDist, bestRank = s, dist, r
		}
	}
	return best
}
