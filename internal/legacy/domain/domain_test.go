package domain

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// seal is the old EncryptAPIKey: a random 12-byte nonce, then GCM.
func seal(t *testing.T, key []byte, plain string) []byte {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	return gcm.Seal(nonce, nonce, []byte(plain), nil)
}

// The old master key: the hex PROVIDER_ENCRYPTION_KEY, trimmed, or sha256
// of the exact DSN when it is empty; a key of another length or not hex
// is refused, as the old server refused to start.
func TestOldKey(t *testing.T) {
	env := strings.Repeat("ab", 32)
	dsn := "postgres://u:p@h/db?sslmode=disable"
	sum := sha256.Sum256([]byte(dsn))
	for _, c := range []struct {
		name, env, dsn string
		want           []byte
		err            error
	}{
		{"env key", env, dsn, bytes.Repeat([]byte{0xab}, 32), nil},
		{"env key with spaces", "  " + env + "\n", dsn, bytes.Repeat([]byte{0xab}, 32), nil},
		{"no env: the DSN's hash", "", dsn, sum[:], nil},
		{"blank env: the DSN's hash", "   ", dsn, sum[:], nil},
		{"not hex", strings.Repeat("zz", 32), dsn, nil, ErrKey},
		{"too short", "abcd", dsn, nil, ErrKey},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := OldKey(c.env, c.dsn)
			if !errors.Is(err, c.err) || !bytes.Equal(got, c.want) {
				t.Fatalf("OldKey = %x, %v; want %x, %v", got, err, c.want, c.err)
			}
		})
	}
	other, _ := OldKey("", dsn+"&x=1")
	if bytes.Equal(other, sum[:]) {
		t.Fatal("a different DSN derived the same key")
	}
}

// A key the old server sealed opens under the old key and nowhere else;
// a short or tampered ciphertext is undecryptable, not a panic.
func TestDecrypt(t *testing.T) {
	key, _ := OldKey(strings.Repeat("cd", 32), "")
	sealed := seal(t, key, "sk-secret")
	if got, err := Decrypt(key, sealed); err != nil || got != "sk-secret" {
		t.Fatalf("Decrypt = %q, %v", got, err)
	}
	wrong, _ := OldKey("", "postgres://elsewhere")
	tampered := bytes.Clone(sealed)
	tampered[len(tampered)-1] ^= 1
	for name, c := range map[string]struct{ key, sealed []byte }{
		"another key": {wrong, sealed}, "tampered": {key, tampered}, "too short": {key, sealed[:5]}, "empty": {key, nil},
	} {
		if _, err := Decrypt(c.key, c.sealed); !errors.Is(err, ErrUndecryptable) {
			t.Errorf("%s: %v, want ErrUndecryptable", name, err)
		}
	}
}

// The new root key is the old key in hex: 64 hex digits that decode back
// to it.
func TestRootKey(t *testing.T) {
	key, _ := OldKey("", "postgres://h/db")
	root := RootKey(key)
	back, err := hex.DecodeString(root)
	if len(root) != 64 || err != nil || !bytes.Equal(back, key) {
		t.Fatalf("RootKey = %q", root)
	}
}

// Under OIDC a well-formed sub is the Owner and keeps the user's hash;
// another sub is a fresh Owner; the auth-off user "" has no account. In the
// single user form only "" is the user.
func TestAccountOf(t *testing.T) {
	oidc := Identity{Issuer: "https://idp.example", SingleIssuer: "single", SingleSubject: "owner"}
	single := Identity{SingleIssuer: "single", SingleSubject: "owner"}
	for _, c := range []struct {
		name string
		id   Identity
		user string
		want Account
		err  error
	}{
		{"numeric sub", oidc, "310492837465019283", Account{"https://idp.example", "310492837465019283", "310492837465019283", true}, nil},
		{"sub with a pipe", oidc, "auth0|bob", Account{Issuer: "https://idp.example", Subject: "auth0|bob"}, nil},
		{"sub with an at", oidc, "bob@example.com", Account{Issuer: "https://idp.example", Subject: "bob@example.com"}, nil},
		{"too long sub", oidc, strings.Repeat("a", kernel.MaxIDLen+1),
			Account{Issuer: "https://idp.example", Subject: strings.Repeat("a", kernel.MaxIDLen+1)}, nil},
		{"auth-off user under OIDC", oidc, "", Account{}, ErrNoAccount},
		{"auth-off user, single", single, "", Account{Issuer: "single", Subject: "owner"}, nil},
		{"OIDC user, single", single, "310492837465019283", Account{}, ErrNoAccount},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := AccountOf(c.id, c.user)
			if !errors.Is(err, c.err) || got != c.want {
				t.Fatalf("AccountOf = %+v, %v; want %+v, %v", got, err, c.want, c.err)
			}
		})
	}
}

func ptr(s string) *string { return &s }

// Thinking as the old backfill left it: the switch true is high, false
// off; NULL and "" unset; a level kept; a word no level parses unset.
func TestThinking(t *testing.T) {
	for _, c := range []struct {
		in   *string
		want kernel.ThinkingLevel
		ok   bool
	}{
		{nil, "", true}, {ptr(""), "", true}, {ptr("true"), kernel.ThinkingHigh, true}, {ptr("false"), kernel.ThinkingOff, true},
		{ptr("medium"), kernel.ThinkingMedium, true}, {ptr("auto"), kernel.ThinkingAuto, true},
		{ptr("Not A Level!"), "", false},
	} {
		got, ok := Thinking(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("Thinking(%v) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// Mode as the old backfills left it: the temporary agent is agent mode and
// no agent on any role; an assistant row from before modes is agent mode
// with an agent, chat mode without; a stored mode is kept; a user row
// without one stays without.
func TestMode(t *testing.T) {
	for _, c := range []struct{ role, mode, agent, wantMode, wantAgent string }{
		{"assistant", "chat", TemporaryAgent, "agent", ""},
		{"user", "", TemporaryAgent, "agent", ""},
		{"assistant", "", "agent_x", "agent", "agent_x"},
		{"assistant", "", "", "chat", ""},
		{"assistant", "chat", "agent_x", "chat", "agent_x"},
		{"user", "", "agent_x", "", "agent_x"},
		{"tool", "", "", "", ""},
	} {
		m, a := Mode(c.role, c.mode, c.agent)
		if m != c.wantMode || a != c.wantAgent {
			t.Errorf("Mode(%q, %q, %q) = %q, %q; want %q, %q", c.role, c.mode, c.agent, m, a, c.wantMode, c.wantAgent)
		}
	}
}
