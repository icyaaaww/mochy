package probe

import (
	"encoding/json"
	"math"
	"testing"

	"github.com/mochyai/mochy/internal/model/domain"
)

// An upstream's model list is untrusted. Whatever numbers it gives, every
// model that comes out serializes, has a window and output limit inside
// 0..MaxInt32 (none when the number is not a usable count), and a price
// that is absent or finite and not negative: one odd model must not take
// the list down with it, nor turn the answer to the settings page into an
// empty body. Odd fields read as none, the other models are kept.
func TestHostileModelListsStayUsable(t *testing.T) {
	huge := `1e30`
	bodies := map[string]string{
		"words that parse as numbers": `{"data":[{"id":"a","context_length":"NaN","max_output_tokens":"Infinity","pricing":{"prompt":"NaN","completion":"1"}},
			{"id":"c","pricing":{"prompt":"1","completion":"-Inf"}},
			{"id":"b","context_length":"+Inf","pricing":{"prompt":"Inf","completion":"Infinity"}},{"id":"ok","context_length":128000,"pricing":{"prompt":"0.000001","completion":"0.000002"}}]}`,
		"counts beyond any window": `{"data":[{"id":"a","context_length":` + huge + `,"context_window":4096,"max_output_tokens":9223372036854775807},
			{"id":"b","max_context_length":-5,"max_input_tokens":1e400},{"id":"ok","context_length":128000}]}`,
		"prices that overflow when scaled": `{"data":[{"id":"a","pricing":{"prompt":"1e305","completion":"1e300"}},
			{"id":"b","pricing":{"prompt":"-0.5","completion":"-1"}},{"id":"ok","pricing":{"prompt":"0.000001","completion":"0.000002"}}]}`,
		"control characters in ids and names": `{"data":[{"id":"a\u0000b","name":"line\nbreak\u001b[31m"},{"id":"ok","name":"Fine"}]}`,
	}
	parsers := map[string]func([]byte) ([]domain.ChannelModel, error){
		"openai": parseOpenAI, "anthropic": parseAnthropic, "openrouter": parseOpenRouter,
	}
	for bname, body := range bodies {
		for pname, parse := range parsers {
			ms, err := parse([]byte(body))
			if err != nil {
				t.Errorf("%s/%s: %v", pname, bname, err)
				continue
			}
			if _, err := json.Marshal(ms); err != nil {
				t.Errorf("%s/%s: the list does not serialize: %v", pname, bname, err)
			}
			var kept bool
			for _, m := range ms {
				kept = kept || m.ID == "ok"
				for _, n := range []int{m.ContextWindow, m.MaxOutput} {
					if n < 0 || n > math.MaxInt32 {
						t.Errorf("%s/%s: model %q count %d out of range", pname, bname, m.ID, n)
					}
				}
				for _, p := range []*float64{m.PriceIn, m.PriceOut} {
					if p != nil && (math.IsNaN(*p) || math.IsInf(*p, 0) || *p < 0) {
						t.Errorf("%s/%s: model %q price %v", pname, bname, m.ID, *p)
					}
				}
			}
			if !kept {
				t.Errorf("%s/%s: the sound model was lost from %v", pname, bname, ids(ms))
			}
		}
	}

	// A usable count later in the fallback chain still wins over an unusable first.
	ms, err := parseOpenAI([]byte(`{"data":[{"id":"a","context_length":1e30,"context_window":4096}]}`))
	if err != nil || len(ms) != 1 || ms[0].ContextWindow != 4096 {
		t.Fatalf("fallback window: %+v, %v", ms, err)
	}

	// Gemini's limits come through the same reader.
	gm, _, err := parseGemini([]byte(`{"models":[{"name":"models/g","supportedGenerationMethods":["generateContent"],
		"inputTokenLimit":1e30,"outputTokenLimit":"NaN"}]}`))
	if err != nil || len(gm) != 1 || gm[0].ContextWindow != 0 || gm[0].MaxOutput != 0 {
		t.Fatalf("gemini limits: %+v, %v", gm, err)
	}

	// AiHubMix's catalog prices come through the same reader: an infinite
	// price passes a "not negative" check, so only the reader keeps it out.
	cat, err := parseCatalog([]byte(`{"data":[
		{"model_id":"a","types":"llm","context_length":"NaN","pricing":{"input":"Infinity","output":1}},
		{"model_id":"b","types":"llm","pricing":{"input":1,"output":"+Inf"}},
		{"model_id":"c","types":"llm","pricing":{"input":1,"output":2}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	got := enrich([]domain.ChannelModel{{ID: "a"}, {ID: "b"}, {ID: "c"}}, cat)
	if _, err := json.Marshal(got); err != nil || len(got) != 3 {
		t.Fatalf("enriched %+v, %v", got, err)
	}
	if got[0].PriceIn != nil || got[1].PriceIn != nil || got[2].PriceIn == nil || *got[2].PriceIn != 1 {
		t.Fatalf("catalog prices: %+v", got)
	}
}
