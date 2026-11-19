package domain

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"strings"
)

// The stage-1 reply contract: one strict two-field JSON object.
const (
	StageOneOutputSchema = `{"type":"object","properties":{"rollout_summary":{"type":"string"},"rollout_slug":{"type":"string"}},"required":["rollout_summary","rollout_slug"],"additionalProperties":false}`
	// OutputSchemaName is the wire name upstream gives every strict output
	// schema (codex-api/src/common.rs).
	OutputSchemaName = "codex_output_schema"
)

// secretPatterns are upstream's codex-secrets patterns, then the key
// prefixes of the common providers upstream's list misses (sk-proj- keys
// carry dashes its sk- pattern stops at).
var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i:\bBearer)[ \t]+[A-Za-z0-9._~+/-]{16,}=*`),
	regexp.MustCompile(`sk-[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`(?i)\b(api[_-]?key|token|secret|password)\b(\s*[:=]\s*)(["']?)[^\s"']{8,}`),
	regexp.MustCompile(`\bsk-(?:proj|ant|svcacct|admin)-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`),
}

// RedactSecrets replaces every secret-shaped token with [REDACTED_SECRET].
func RedactSecrets(text string) string {
	for i, pattern := range secretPatterns {
		replacement := "[REDACTED_SECRET]"
		switch i {
		case 0:
			replacement = "Bearer " + replacement
		case 3:
			replacement = "${1}${2}${3}" + replacement
		}
		text = pattern.ReplaceAllString(text, replacement)
	}
	return text
}

// ErrInvalidOutput is a stage-1 reply outside the contract.
var ErrInvalidOutput = errors.New("memory: invalid stage-1 output")

// ParseStageOneOutput reads a stage-1 reply: anything but the strict
// two-string object fails. The summary is redacted and kept within 9,000
// bytes, the slug redacted.
func ParseStageOneOutput(raw string) (summary, slug string, err error) {
	var out struct {
		Summary string `json:"rollout_summary"`
		Slug    string `json:"rollout_slug"`
	}
	if err = DecodeArgs(raw, &out, "rollout_summary", "rollout_slug"); err != nil {
		return "", "", errors.Join(ErrInvalidOutput, err)
	}
	return TruncateBytes(RedactSecrets(out.Summary), 9000), RedactSecrets(out.Slug), nil
}

// InputError is an argument the model got wrong: the tool reports it to
// the model instead of failing the call.
type InputError struct{ Err error }

func (e InputError) Error() string { return e.Err.Error() }
func (e InputError) Unwrap() error { return e.Err }

// DecodeArgs decodes one JSON object into out: required keys must be
// present and not null, unknown keys and trailing data are refused. Every
// failure is an InputError.
func DecodeArgs(raw string, out any, required ...string) error {
	err := decodeArgs(raw, out, required)
	if err != nil {
		return InputError{err}
	}
	return nil
}

func decodeArgs(raw string, out any, required []string) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return err
	}
	if fields == nil {
		return errors.New("arguments must be an object")
	}
	for _, key := range required {
		if v, ok := fields[key]; !ok || string(v) == "null" {
			return errors.New("missing required argument: " + key)
		}
	}
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		return err
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("unexpected trailing arguments")
	}
	return nil
}
