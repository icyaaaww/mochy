package probe

import "testing"

func TestParseAnthropicMaxOutput(t *testing.T) {
	body := []byte(`{"data":[
		{"id":"claude-opus-5-5","display_name":"Claude Opus 5.5","max_input_tokens":1000000,"max_tokens":128000},
		{"id":"claude-proxy-small","display_name":"Small","max_input_tokens":200000,"max_output_tokens":64000}
	]}`)
	got, err := parseAnthropic(body)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("len = %d, want 2", len(got))
	}
	if got[0].ContextWindow != 1_000_000 || got[0].MaxOutput != 128_000 {
		t.Fatalf("first = %+v, want 1M/128K", got[0])
	}
	if got[1].ContextWindow != 200_000 || got[1].MaxOutput != 64_000 {
		t.Fatalf("second = %+v, want 200K/64K", got[1])
	}
}
