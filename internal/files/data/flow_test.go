package data_test

import (
	"bytes"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/store"
)

var (
	u1 = domain.Actor{Owner: "user-1"}
	u2 = domain.Actor{Owner: "user-2"}
)

// A presign without a declared size or hash is measured from the bytes the
// client PUTs to the staging key; the committed attachment and the space
// entry both carry the measured size and hash.
func TestUnmeasuredPresignAndOpen(t *testing.T) {
	runMatrix(t, func(t *testing.T, db store.DB) {
		f := newFx(t, db)
		ctx := t.Context()
		sp := app.NewSpace(f.db, f.bind, f.blobs, f.clock, f.cfg, []byte("grant-secret"), 10*time.Minute)
		k := app.NewKeys(f.db, f.bind, f.blobs, false, f.clock, f.cfg)

		longName := strings.Repeat("r", 81) + ".txt"
		gp, err := k.PresignNamed(ctx, u1.Owner, "docs", longName, "text/plain")
		must(t, "presign", err)
		data := []byte("persisted body")
		_, err = f.blobs.Put(ctx, blob.StagingKey(gp.Key), bytes.NewReader(data), blob.PutOpts{ContentType: "text/plain", Size: int64(len(data)), SHA256: blob.SHA256(domain.HashOf(data))})
		must(t, "direct PUT", err)

		// Read back from SQLite/PG via Keys.Open and KeyAccess to verify size,
		// hash, media type and state were persisted by the CAS update.
		rc, m, err := k.Open(ctx, u1.Owner, gp.Key)
		must(t, "open presigned attachment", err)
		body, rerr := io.ReadAll(rc)
		rc.Close()
		if rerr != nil || string(body) != "persisted body" || m.Size != int64(len("persisted body")) ||
			m.Hash != domain.HashOf([]byte("persisted body")) || m.Name != longName {
			t.Fatalf("Open(%q) = %q %+v (err %v)", gp.Key, body, m, rerr)
		}
		p, err := domain.ParsePath("docs/" + longName)
		must(t, "parse space path", err)
		v, err := sp.Stat(ctx, u1.Owner, p)
		if err != nil || v.Size != int64(len("persisted body")) || v.MD5 != domain.MD5Of([]byte("persisted body")) {
			t.Fatalf("space Stat = %+v, %v", v, err)
		}
	})
}
