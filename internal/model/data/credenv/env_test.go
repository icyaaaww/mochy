package credenv_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/model/app"
	"github.com/mochyai/mochy/internal/model/app/credtest"
	"github.com/mochyai/mochy/internal/model/data/credenv"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/testkit/contract"
)

const prefix = "MOCHY_CREDENV_TEST_"

func varName(b domain.Binding) string {
	return prefix + strings.ToUpper(strings.ReplaceAll(string(b.ChannelID), "-", "_"))
}

func envRef(name string) domain.CredentialRef {
	return domain.CredentialRef{Kind: domain.RefEnv, Payload: []byte(name)}
}

func fixture(t *testing.T) credtest.Fixture {
	return credtest.Fixture{
		Source: credenv.New(credenv.Allow{Prefixes: []string{prefix}}),
		Put: func(t *testing.T, b domain.Binding, plain string) domain.CredentialRef {
			t.Setenv(varName(b), plain)
			return envRef(varName(b))
		},
		Missing: func(t *testing.T, b domain.Binding) []domain.CredentialRef {
			t.Setenv(prefix+"EMPTY", "")
			return []domain.CredentialRef{envRef(prefix + "NEVER_SET_42"), envRef(prefix + "EMPTY")}
		},
		Foreign: []domain.CredentialRef{{Kind: domain.RefSealed, KeyID: "k", Payload: []byte("ct")}, {Kind: "vault"}},
		NotApplicable: contract.NotApplicable{
			"BindingChecked": "an environment variable is the same for every binding",
			"Rotate":         "there is no key; the value is the variable",
			"BadKeyring":     "there is no keyring",
			"KeyID":          "there is no key material",
			"OtherDomain":    "there is no key to derive a subkey from",
			"Zero":           "it resolves the values it holds; only the zero source resolves every ref to nothing",
		},
		Disallowed: func(t *testing.T) domain.CredentialRef {
			t.Setenv("MOCHY_NOT_ALLOWED_KEY", "sk-outside")
			return envRef("MOCHY_NOT_ALLOWED_KEY")
		},
	}
}

func TestContract(t *testing.T) { credtest.Run(t, fixture) }

func TestContractThroughCredentials(t *testing.T) {
	credtest.Run(t, func(t *testing.T) credtest.Fixture {
		f := fixture(t)
		f.Source = app.NewCredentials(nil, f.Source, nil, nil)
		return f
	})
}

func TestAllowlist(t *testing.T) {
	t.Setenv("OPENAI_API_KEY", "sk-exact")
	t.Setenv("OPENAI_API_KEY_2", "sk-near")
	t.Setenv("OPS_KEY_A", "sk-prefixed")
	e := credenv.New(credenv.Allow{Names: []string{"OPENAI_API_KEY"}, Prefixes: []string{"OPS_KEY_", ""}})
	tests := []struct {
		name string
		want string
		err  error
	}{
		{"OPENAI_API_KEY", "sk-exact", nil},
		{"OPENAI_API_KEY_2", "", app.ErrUnsupportedRef},
		{"OPS_KEY_A", "sk-prefixed", nil},
		{"OPS_KEY", "", app.ErrUnsupportedRef},
		{"", "", app.ErrUnsupportedRef},
	}
	for _, tt := range tests {
		s, err := e.Resolve(context.Background(), domain.Binding{}, envRef(tt.name))
		if !errors.Is(err, tt.err) || s.Reveal() != tt.want {
			t.Errorf("%q: Resolve = %q, %v; want %q, %v", tt.name, s.Reveal(), err, tt.want, tt.err)
		}
	}
}

// The allowlist is copied: changing the caller's slice later grants nothing.
func TestAllowCopied(t *testing.T) {
	t.Setenv("LATE_KEY", "sk-late")
	names := []string{"EARLY_KEY"}
	e := credenv.New(credenv.Allow{Names: names})
	names[0] = "LATE_KEY"
	if _, err := e.Resolve(context.Background(), domain.Binding{}, envRef("LATE_KEY")); !errors.Is(err, app.ErrUnsupportedRef) {
		t.Fatalf("err = %v", err)
	}
}
