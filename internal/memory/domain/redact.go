package domain

import "regexp"

// secretPatterns cover common provider and credential formats redacted before
// conversation excerpts are passed to the background librarian.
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

// InputError is a caller error on a memory file path.
type InputError struct{ Err error }

func (e InputError) Error() string { return e.Err.Error() }
func (e InputError) Unwrap() error { return e.Err }
