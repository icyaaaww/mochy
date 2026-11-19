package sql

import (
	"crypto/rand"
	"testing"

	egressdomain "github.com/mochyai/mochy/internal/egress/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

type repoCase struct {
	name string
	fn   func(t *testing.T, db store.DB)
}

// runMatrix runs the cases on one instance of each engine; cases mint
// their own ids so they do not see each other's rows.
func runMatrix(t *testing.T, cases []repoCase) {
	matrix.Run(t, []store.Migrations{Migrations()}, func(t *testing.T, db store.DB) {
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) { c.fn(t, db) })
		}
	})
}

func uid(prefix string) string { return prefix + "_" + rand.Text() }

func owner() kernel.OwnerID { return kernel.OwnerID(uid("own")) }

func sealedCred(hint string) domain.Credential {
	return domain.Credential{Ref: domain.CredentialRef{Kind: domain.RefSealed, KeyID: "k1",
		Payload: []byte("cipher-" + hint)}, Hint: hint}
}

func newChannel(t *testing.T, scope domain.Scope, name string) *domain.Channel {
	t.Helper()
	loc := domain.Location{Kind: egressdomain.LocationServer}
	if !scope.IsSystem() {
		loc = domain.Location{Kind: egressdomain.LocationMachine, Machine: "mach_1"}
	}
	c, err := domain.NewChannel(domain.ChannelID(uid("ch")), scope, name, "https://api.example.com/v1",
		domain.FormatOpenAI, loc, sealedCred("abcd"), domain.DialectParams{"org": "x"})
	if err != nil {
		t.Fatalf("NewChannel: %v", err)
	}
	return c
}

func caps() domain.Capabilities {
	return domain.Capabilities{
		Modalities: domain.Modalities{In: []domain.Modality{domain.ModalityText, domain.ModalityImage},
			Out: []domain.Modality{domain.ModalityText}},
		Thinking: domain.ThinkingSupport{Levels: []kernel.ThinkingLevel{kernel.ThinkingOff, kernel.ThinkingHigh},
			Default: kernel.ThinkingOff},
		Limits: domain.Limits{ContextWindow: 128000, MaxOutput: 8000},
	}
}

func newModel(t *testing.T, scope domain.Scope, name string) *domain.CatalogModel {
	t.Helper()
	m, err := domain.NewCatalogModel(domain.ModelID(uid("mdl")), scope, name, caps())
	if err != nil {
		t.Fatalf("NewCatalogModel: %v", err)
	}
	return m
}
