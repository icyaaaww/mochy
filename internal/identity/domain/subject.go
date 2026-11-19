package domain

import "fmt"

// IssuerID namespaces a subject. It is the provider's External.Issuer
// verbatim: "single" for both single-user providers, the issuer URL for oidc.
type IssuerID string

// SingleIssuer is the issuer both single-user providers (local, builtin)
// report.
const SingleIssuer IssuerID = "single"

// IssuerKind is derived from an IssuerID and decides the default admin
// rule.
type IssuerKind string

const (
	KindSingle IssuerKind = "single"
	KindOIDC   IssuerKind = "oidc"
)

// Kind returns the kind of the issuer.
func (i IssuerID) Kind() IssuerKind {
	if i == SingleIssuer {
		return KindSingle
	}
	return KindOIDC
}

// SubjectRef is the global identity of an authenticated subject.
type SubjectRef struct {
	Issuer  IssuerID
	Subject string
}

// NewSubjectRef returns the ref or ErrInvalidSubjectRef when either part is
// empty.
func NewSubjectRef(issuer, subject string) (SubjectRef, error) {
	ref := SubjectRef{Issuer: IssuerID(issuer), Subject: subject}
	if err := ref.validate(); err != nil {
		return SubjectRef{}, err
	}
	return ref, nil
}

func (r SubjectRef) validate() error {
	if r.Issuer == "" || r.Subject == "" {
		return fmt.Errorf("%w: issuer %q subject %q", ErrInvalidSubjectRef, r.Issuer, r.Subject)
	}
	return nil
}
