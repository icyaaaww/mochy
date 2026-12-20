// Package redact provides stateless secret redaction for conversation text
// and tool outputs before they are shared across sessions.
package redact

import (
	"regexp"
	"strings"
)

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i:\bBearer)[ \t]+[A-Za-z0-9._~+/-]{16,}=*`),
	regexp.MustCompile(`sk-[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]{16}\b`),
	regexp.MustCompile(`(?i)\b(api[_-]?key|token|secret|password)\b(["']?\s*[:=]\s*["']?)[^\s"',}\]]{8,}`),
	regexp.MustCompile(`\bsk-(?:proj|ant|svcacct|admin)-[A-Za-z0-9_-]{16,}`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{20,}`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}`),
	regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}`),
}

var sensitiveKeyPattern = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(api[_-]?keys?|tokens?|secrets?|passwords?)(?:$|[^a-z0-9])`)

// IsSensitiveKey reports whether a structured field/map key names a secret
// credential (for example api_key, token, secret, password). Matching is
// intentionally conservative (keys like token_count or secret_name also match).
func IsSensitiveKey(key string) bool {
	return sensitiveKeyPattern.MatchString(key)
}

// truncatedTailPatterns match secret prefixes cut off right at the end of a
// pre-truncated preview (for example an activity projection truncated at 200
// runes before redaction).
var truncatedTailPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i:\bBearer)[ \t]+[A-Za-z0-9._~+/-]+$`),
	regexp.MustCompile(`sk-(?:(?:proj|ant|svcacct|admin)-)?[A-Za-z0-9_-]+$`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]+$`),
	regexp.MustCompile(`(?i)\b(api[_-]?key|token|secret|password)\b(["']?\s*[:=]\s*["']?)[^\s"',}\]]+$`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]+$`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]+$`),
	regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]+$`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]+$`),
}

var queryTokenPattern = regexp.MustCompile(`(?i)([?&](?:token|signature|x-amz-signature)=)[^&\s"'<>]+`)

// URLTokens redacts ?token=..., &Signature=..., and &X-Amz-Signature=... query
// values in URLs and log lines.
func URLTokens(text string) string {
	return queryTokenPattern.ReplaceAllString(text, "${1}[REDACTED]")
}

// Secrets replaces every secret-shaped token in text with [REDACTED_SECRET].
func Secrets(text string) string {
	text = URLTokens(text)
	for i, pattern := range secretPatterns {
		replacement := "[REDACTED_SECRET]"
		switch i {
		case 0:
			replacement = "Bearer " + replacement
		case 3:
			replacement = "${1}${2}" + replacement
		}
		text = pattern.ReplaceAllString(text, replacement)
	}
	return text
}

// TruncatedPreview redacts complete secrets and any partial secret prefix cut
// off right at the end of a pre-truncated preview or auto-title string
// (including strings truncated with a trailing "..." or "…").
func TruncatedPreview(text string) string {
	text = Secrets(text)
	suffix := ""
	switch {
	case strings.HasSuffix(text, "..."):
		text = strings.TrimSuffix(text, "...")
		suffix = "..."
	case strings.HasSuffix(text, "…"):
		text = strings.TrimSuffix(text, "…")
		suffix = "…"
	}
	for i, pattern := range truncatedTailPatterns {
		replacement := "[REDACTED_SECRET]"
		switch i {
		case 0:
			replacement = "Bearer " + replacement
		case 3:
			replacement = "${1}${2}" + replacement
		}
		text = pattern.ReplaceAllString(text, replacement)
	}
	return text + suffix
}

// potentialSecretTailPatterns match any unfinished secret prefix at the end of
// a streaming chunk (including right after a keyword delimiter such as
// "Bearer ", "sk-", or "password=") so chunked readers know to read ahead
// before truncating.
var potentialSecretTailPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i:\bBearer)[ \t]+[A-Za-z0-9._~+/-]*$`),
	regexp.MustCompile(`sk-(?:(?:proj|ant|svcacct|admin)-)?[A-Za-z0-9_-]*$`),
	regexp.MustCompile(`\bAKIA[0-9A-Z]*$`),
	regexp.MustCompile(`(?i)\b(api[_-]?key|token|secret|password)\b["']?\s*[:=]\s*["']?[^\s"',}\]]*$`),
	regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]*$`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]*$`),
	regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]*$`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]*$`),
}

// EndsWithPotentialSecret reports whether text ends inside an unfinished token
// that could complete one of secretPatterns if more bytes follow (for example
// across streaming chunks).
func EndsWithPotentialSecret(text string) bool {
	if text == "" {
		return false
	}
	last := text[len(text)-1]
	if last == '\n' || last == '\r' {
		return false
	}
	// Inspect at most the last 96 bytes so check cost stays O(1).
	tail := text
	if len(tail) > 96 {
		tail = tail[len(tail)-96:]
	}
	for _, pat := range potentialSecretTailPatterns {
		if pat.MatchString(tail) {
			return true
		}
	}
	return false
}
