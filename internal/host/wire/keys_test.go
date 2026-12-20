package wire

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"sync"
	"testing"

	"github.com/mochyai/mochy/internal/blob/localfs"
	"github.com/mochyai/mochy/internal/host/app"
	hostdata "github.com/mochyai/mochy/internal/host/data"
	hostdomain "github.com/mochyai/mochy/internal/host/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// keyStore is an in-memory RootKeyStore; raced makes Create find a key
// written meanwhile.
type keyStore struct {
	k       *kernel.Secret
	raced   *kernel.Secret
	loadErr error
	creates int
}

func (s *keyStore) Load() (kernel.Secret, error) {
	switch {
	case s.loadErr != nil:
		return kernel.Secret{}, s.loadErr
	case s.k == nil:
		return kernel.Secret{}, app.ErrNoRootKey
	}
	return *s.k, nil
}

func (s *keyStore) Create(k kernel.Secret) error {
	s.creates++
	if s.raced != nil {
		s.k = s.raced
	}
	if s.k != nil {
		return app.ErrExists
	}
	s.k = &k
	return nil
}

func TestRootKey(t *testing.T) {
	t.Parallel()
	stored, other := kernel.NewSecret("stored"), kernel.NewSecret("other")
	for _, c := range []struct {
		name       string
		configured kernel.Secret
		single     bool
		store      *keyStore
		want       string // "" means a fresh 64-hex key
		wantErr    error
		creates    int
	}{
		{"configured wins", kernel.NewSecret("cfg"), false, &keyStore{k: &stored}, "cfg", nil, 0},
		{"multi-process needs one", kernel.Secret{}, false, &keyStore{}, "", app.ErrRootKeyRequired, 0},
		{"single reads the store", kernel.Secret{}, true, &keyStore{k: &stored}, "stored", nil, 0},
		{"single generates once", kernel.Secret{}, true, &keyStore{}, "", nil, 1},
		{"a concurrent create wins", kernel.Secret{}, true, &keyStore{raced: &other}, "other", nil, 1},
		{"store errors pass", kernel.Secret{}, true, &keyStore{loadErr: errBoom}, "", errBoom, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := RootKey(c.configured, c.single, c.store)
			if !errors.Is(err, c.wantErr) || c.store.creates != c.creates {
				t.Fatalf("err = %v creates %d; want %v, %d", err, c.store.creates, c.wantErr, c.creates)
			}
			if err != nil {
				return
			}
			if c.want == "" && len(got.Reveal()) != 64 || c.want != "" && got.Reveal() != c.want {
				t.Fatalf("key = %q, want %q", got.Reveal(), c.want)
			}
			if c.creates == 1 && c.store.k.Reveal() != got.Reveal() {
				t.Fatal("generated key not stored")
			}
		})
	}
}

func TestDeriveKeys(t *testing.T) {
	t.Parallel()
	a, err := DeriveKeys(kernel.NewSecret("root-a"))
	if err != nil {
		t.Fatal(err)
	}
	again, _ := DeriveKeys(kernel.NewSecret("root-a"))
	b, _ := DeriveKeys(kernel.NewSecret("root-b"))
	if fmt.Sprint(a) != fmt.Sprint(again) {
		t.Fatal("derivation is not deterministic")
	}
	if a.KeyID == b.KeyID || len(a.KeyID) != 16 {
		t.Fatalf("key ids %q %q", a.KeyID, b.KeyID)
	}
	subs := [][]byte{a.ChannelCred, a.EgressRelay, a.MachineRelay, a.FilesPut, a.WebCred, a.PreviewCookie, b.ChannelCred}
	for i := range subs {
		if len(subs[i]) != 32 {
			t.Fatalf("subkey %d has %d bytes", i, len(subs[i]))
		}
		for j := range i {
			if bytes.Equal(subs[i], subs[j]) {
				t.Fatalf("subkeys %d and %d are equal", i, j)
			}
		}
	}
	if _, err := DeriveKeys(kernel.Secret{}); !errors.Is(err, app.ErrRootKeyRequired) {
		t.Fatalf("empty root: %v", err)
	}
}

// TestUserHashKey: a root key of 64 hex digits hashes users under its
// decoded bytes, the key the old system hashed them under when the root
// key is that key in hex; any other root key under its own bytes.
func TestUserHashKey(t *testing.T) {
	t.Parallel()
	old := bytes.Repeat([]byte{0xab}, 32)
	k, err := DeriveKeys(kernel.NewSecret(fmt.Sprintf("%x", old)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(k.UserHash, old) {
		t.Fatalf("user hash key = %x; want the decoded root %x", k.UserHash, old)
	}
	if bytes.Equal(k.UserHash, k.ChannelCred) {
		t.Fatal("the user hash key is the channel-cred subkey")
	}
	for _, root := range []string{"root-a", fmt.Sprintf("%x", old)[:63] + "z"} {
		k, _ := DeriveKeys(kernel.NewSecret(root))
		if string(k.UserHash) != root {
			t.Fatalf("root %q: user hash key %q", root, k.UserHash)
		}
	}
}

func TestRootKeyConcurrentFirstBoot(t *testing.T) {
	t.Parallel()
	const contenders = 16
	for trial := range 10 {
		sd, err := hostdata.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		keys := make([]kernel.Secret, contenders)
		errs := make([]error, contenders)
		for i := range contenders {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				<-start
				keys[i], errs[i] = RootKey(kernel.Secret{}, true, sd)
			}(i)
		}
		close(start)
		wg.Wait()

		stored, err := sd.Load()
		if err != nil || len(stored.Reveal()) != 64 {
			t.Fatalf("trial %d: stored = %q, %v", trial, stored.Reveal(), err)
		}
		for i := range contenders {
			if errs[i] != nil || keys[i].Reveal() != stored.Reveal() {
				t.Fatalf("trial %d contender %d: key %q err %v, want %q",
					trial, i, keys[i].Reveal(), errs[i], stored.Reveal())
			}
		}
	}
}

type syncedKeyStore struct {
	dir     *hostdata.Dir
	first   bool
	barrier *sync.WaitGroup
	key     kernel.Secret
}

func (s *syncedKeyStore) Load() (kernel.Secret, error) {
	k, err := s.dir.Load()
	if err == nil {
		s.key = k
	}
	if !s.first {
		s.first = true
		s.barrier.Done()
		s.barrier.Wait()
	}
	return k, err
}

func (s *syncedKeyStore) Create(k kernel.Secret) error {
	err := s.dir.Create(k)
	if err == nil {
		s.key = k
	}
	return err
}

// Two concurrent first-boot assemblies on the same state and blob directories
// leave one surviving runtime whose in-memory root key matches the stored key.
func TestConcurrentAssemblyPreservesWinnerRootKey(t *testing.T) {
	t.Parallel()
	matrix.Run(t, Migrations(), func(t *testing.T, db store.DB) {
		for trial := range 5 {
			dir := t.TempDir()
			sd, err := hostdata.Open(dir)
			if err != nil {
				t.Fatal(err)
			}
			plan, err := hostdomain.Plan(hostdomain.BinaryServer, hostdomain.RawConfig{
				Form:    hostdomain.FormSingle,
				DSN:     "sqlite:unused",
				BlobDir: filepath.Join(dir, "blob"),
				Listen:  "127.0.0.1:0",
				Timings: hostdomain.DefaultTimings(),
			})
			if err != nil {
				t.Fatal(err)
			}
			cat := catalog(nil)
			cat.Blob = maps.Clone(cat.Blob)
			cat.Blob[hostdomain.BlobLocalFS] = func(c hostdomain.RawConfig) (app.BlobProvider, error) {
				b, err := localfs.New(localfs.Config{Root: c.BlobDir, BaseURL: app.BlobPath})
				if err != nil {
					return app.BlobProvider{}, err
				}
				return app.BlobProvider{Store: b, Handler: b.Handler(), Closer: b}, nil
			}
			var wg, barrier sync.WaitGroup
			barrier.Add(2)
			var stores [2]*syncedKeyStore
			var rts [2]app.Runtime
			var errs [2]error
			for i := range 2 {
				stores[i] = &syncedKeyStore{dir: sd, barrier: &barrier}
				wg.Add(1)
				go func(i int) {
					defer wg.Done()
					rts[i], errs[i] = New(cat, nil, stores[i], Options{}).Assemble(context.Background(), plan, db, booting)
				}(i)
			}
			wg.Wait()

			stored, err := sd.Load()
			if err != nil {
				t.Fatal(err)
			}
			alive := 0
			for i := range 2 {
				if errs[i] == nil {
					alive++
					if stores[i].key.Reveal() != stored.Reveal() {
						t.Errorf("trial %d: surviving assembly key %q != stored %q", trial, stores[i].key.Reveal(), stored.Reveal())
					}
					stop(t, rts[i])
				}
			}
			if alive != 1 {
				t.Fatalf("trial %d: %d assemblies succeeded, errs=%v", trial, alive, errs)
			}
		}
	})
}
