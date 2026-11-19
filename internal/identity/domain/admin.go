package domain

import "github.com/mochyai/mochy/internal/kernel"

// AdminRule decides who is an admin. The zero value is an empty Allowlist.
type AdminRule struct {
	soleUser bool
	allow    map[SubjectRef]bool
}

// SoleUser makes the only user of a single-user deployment the admin.
func SoleUser() AdminRule { return AdminRule{soleUser: true} }

// Allowlist makes exactly refs admins, matched on SubjectRef, never email.
func Allowlist(refs ...SubjectRef) AdminRule {
	allow := make(map[SubjectRef]bool, len(refs))
	for _, r := range refs {
		allow[r] = true
	}
	return AdminRule{allow: allow}
}

// RuleFor returns the admin rule of an issuer kind: SoleUser for single-user
// issuers, allowlist for oidc.
func RuleFor(k IssuerKind, allowlist AdminRule) AdminRule {
	if k == KindSingle {
		return SoleUser()
	}
	return allowlist
}

// IsAdmin applies rule to ref.
func IsAdmin(rule AdminRule, ref SubjectRef) bool {
	return rule.soleUser || rule.allow[ref]
}

// ResolvePrincipal composes the caller every other context sees.
func ResolvePrincipal(acc Account, rule AdminRule) kernel.Principal {
	return kernel.Principal{
		Owner:       acc.owner,
		Subject:     acc.ref.Subject,
		DisplayName: string(acc.name),
		Admin:       IsAdmin(rule, acc.ref),
	}
}
