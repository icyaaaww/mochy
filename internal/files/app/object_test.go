package app_test

import (
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/files/domain"
)

// Reading another owner's object, a pending object, or another consumer's
// protected object by ID is NotFound, so existence never leaks.
func TestObjectReadsRefuseAsNotFound(t *testing.T) {
	runStore(t, func(t *testing.T, f *fx) {
		att, err := f.attach(user, "k", "img")
		if err != nil {
			t.Fatal(err)
		}
		memEntry := f.mustWrite(mem, ".memory/m", "secret", "")
		pending, err := f.begin(user, domain.UseAttachment, declOf("p"), "")
		if err != nil {
			t.Fatal(err)
		}
		agent := domain.Actor{Owner: "u1", Consumer: domain.ConsumerAgent}
		open := app.NewOpenObject(f.db, f.bind, f.blobs, f.cfg)
		url := app.NewObjectURL(f.db, f.bind, f.blobs, f.cfg)
		tests := []struct {
			name string
			a    domain.Actor
			id   domain.ObjectID
			want error
		}{
			{"owner reads attachment", user, att, nil},
			{"other owner", other, att, domain.ErrNotFound},
			{"pending", user, pending.ID, domain.ErrNotFound},
			{"unknown", user, "NOPE", domain.ErrNotFound},
			{"user reads memory object", user, domain.ObjectID(memEntry.Token), nil},
			{"agent reads memory object by id", agent, domain.ObjectID(memEntry.Token), domain.ErrNotFound},
		}
		for _, tt := range tests {
			meta, rc, err := open.Do(f.ctx, tt.a, tt.id, 0, -1)
			if !errors.Is(err, tt.want) {
				t.Errorf("%s: open = %v, want %v", tt.name, err, tt.want)
			}
			if err == nil {
				got, _ := io.ReadAll(rc)
				rc.Close()
				if int64(len(got)) != meta.Size {
					t.Errorf("%s: read %d bytes, meta %+v", tt.name, len(got), meta)
				}
			}
			s, _, err := url.Do(f.ctx, tt.a, tt.id)
			if !errors.Is(err, tt.want) {
				t.Errorf("%s: url = %v, want %v", tt.name, err, tt.want)
			}
			if err == nil && s.Method != http.MethodGet {
				t.Errorf("%s: signed %+v", tt.name, s)
			}
		}
	})
}

func TestReadEntryRefusesAsNotFound(t *testing.T) {
	runStore(t, func(t *testing.T, f *fx) {
		f.mustWrite(user, "skills/s/SKILL.md", "s", "")
		read := app.NewReadEntry(f.db, f.bind, f.blobs, f.cfg)
		tests := []struct {
			name string
			a    domain.Actor
			p    string
		}{
			{"other owner", other, "skills/s/SKILL.md"},
			{"other consumer prefix", mem, "skills/s/SKILL.md"},
			{"missing", user, "nope"},
		}
		for _, tt := range tests {
			if _, _, err := read.Do(f.ctx, tt.a, path(t, tt.p), 0, -1); !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("%s: err = %v, want ErrNotFound", tt.name, err)
			}
			if _, _, err := app.NewEntryURL(f.db, f.bind, f.blobs, f.cfg).Do(f.ctx, tt.a, path(t, tt.p)); !errors.Is(err, domain.ErrNotFound) {
				t.Errorf("%s: url err = %v, want ErrNotFound", tt.name, err)
			}
		}
	})
}
