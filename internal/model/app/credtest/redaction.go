package credtest

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
)

// secretValue is the Secret to render: the resolved one when the provider
// holds values, otherwise a fresh Secret around the probe plaintext.
func secretValue(t *testing.T, f Fixture) (kernel.Secret, domain.CredentialRef) {
	if f.Put == nil {
		return kernel.NewSecret(plain), domain.CredentialRef{}
	}
	ref := f.Put(t, alice, plain)
	s, err := f.Source.Resolve(context.Background(), alice, ref)
	if err != nil {
		t.Fatal(err)
	}
	return s, ref
}

// renders covers the outputs the seam names: %v, %+v, %#v, json and slog.
func renders(v any) map[string]string {
	out := map[string]string{
		"%v":  fmt.Sprintf("%v", v),
		"%+v": fmt.Sprintf("%+v", v),
		"%#v": fmt.Sprintf("%#v", v),
	}
	if b, err := json.Marshal(v); err == nil {
		out["json"] = string(b)
	}
	var buf bytes.Buffer
	slog.New(slog.NewTextHandler(&buf, nil)).Info("m", "v", v)
	slog.New(slog.NewJSONHandler(&buf, nil)).Info("m", slog.Any("v", v))
	out["slog"] = buf.String()
	return out
}

func noPlain(t *testing.T, what string, v any) {
	t.Helper()
	for how, s := range renders(v) {
		if strings.Contains(s, plain) {
			t.Fatalf("%s rendered with %s shows the plaintext: %s", what, how, s)
		}
	}
}

func redaction(t *testing.T, f Fixture) {
	s, ref := secretValue(t, f)
	noPlain(t, "Secret", s)
	noPlain(t, "*Secret", &s)
	probes := []domain.Binding{{ChannelID: "ch-2", Owner: "bob"}, alice}
	refs := append([]domain.CredentialRef{ref, {Kind: "vault", Payload: []byte(plain)}}, f.Foreign...)
	for _, b := range probes {
		for _, r := range refs {
			if _, err := f.Source.Resolve(context.Background(), b, r); err != nil {
				if strings.Contains(err.Error(), plain) {
					t.Fatalf("error shows the plaintext: %v", err)
				}
				if ref.Kind == domain.RefSealed && len(ref.Payload) > 0 && strings.Contains(err.Error(), string(ref.Payload)) {
					t.Fatalf("error shows the ciphertext: %v", err)
				}
			}
		}
	}
}

type inner struct {
	Key    kernel.Secret
	hidden kernel.Secret
}

type outer struct {
	Name  string
	In    inner
	inPtr *inner
	List  []kernel.Secret
	Map   map[string]kernel.Secret
}

func redactionNested(t *testing.T, f Fixture) {
	s, _ := secretValue(t, f)
	in := inner{Key: s, hidden: s}
	v := outer{Name: "n", In: in, inPtr: &in, List: []kernel.Secret{s}, Map: map[string]kernel.Secret{"k": s}}
	noPlain(t, "nested Secret", v)
	noPlain(t, "pointer to nested Secret", &v)
}
