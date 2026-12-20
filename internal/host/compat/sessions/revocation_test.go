package sessions

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/mochyai/mochy/internal/blob/localfs"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdata "github.com/mochyai/mochy/internal/files/data"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/identity"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/kernel/logicalclock"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/store"
	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	workapp "github.com/mochyai/mochy/internal/work/app"
	workdomain "github.com/mochyai/mochy/internal/work/domain"
)

type noopReclaim struct{}

func (noopReclaim) EnqueueTx(context.Context, store.Tx, workapp.EnqueueReq) (workdomain.ItemID, bool, error) {
	return "", true, nil
}

// TestCompatSessionsDeletedALiveSiblingB verifies that compat history checks
// revocation BEFORE inlining or signing: deleted file A is returned with
// extra.deleted=true and nil URL/base64data while live sibling B sharing the
// same physical object still gets a signed URL/inline bytes.
func TestCompatSessionsDeletedALiveSiblingB(t *testing.T) {
	matrix.Run(t, []store.Migrations{filesdata.Migrations()}, func(t *testing.T, db store.DB) {
		ctx := t.Context()
		lfs, err := localfs.New(localfs.Config{Root: t.TempDir(), BaseURL: "/api/blob"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = lfs.Close() }) // test cleanup
		clk := logicalclock.New(time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC))
		fcfg, err := filesapp.DeploymentConfig(10<<20, 15*time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		fbind := filesapp.Binder{Rows: filesdata.Bind, Work: noopReclaim{}}
		keys := filesapp.NewKeys(db, fbind, lfs, true, clk, fcfg)
		space := filesapp.NewSpace(db, fbind, lfs, clk, fcfg, []byte("test-key-32-bytes-0123456789abcd"), 10*time.Minute)

		meta, err := keys.UploadDraft(ctx, filesapp.UploadRequest{
			Actor: filesdomain.Actor{Owner: owner}, Filename: "img.png", MediaType: "image/png", Data: []byte("png-data"),
		}, "compat-sess-1")
		if err != nil {
			t.Fatal(err)
		}
		pA, _ := filesdomain.ParsePath("Uploads/A/img.png")
		pB, _ := filesdomain.ParsePath("Saved/B/img.png")
		vA, err := space.CopyAttachment(ctx, owner, meta.Key, pA, nil)
		if err != nil {
			t.Fatal(err)
		}
		vB, err := space.CopyEntry(ctx, owner, pA, pB, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			return fbind.Bind(ctx, tx).InsertReferences([]filesdomain.FileReference{
				{Owner: owner, RefKind: filesdomain.RefKindConvNode, RefID: "b1:n1:0", ObjectID: meta.ID, FileID: vA.FileID, BranchID: "b1", NodeID: "n1", CreatedAt: clk.Now()},
				{Owner: owner, RefKind: filesdomain.RefKindConvNode, RefID: "b1:n1:1", ObjectID: meta.ID, FileID: vB.FileID, BranchID: "b1", NodeID: "n1", CreatedAt: clk.Now()},
			})
		}); err != nil {
			t.Fatal(err)
		}

		// Force-delete A while sibling B stays live!
		imp, err := space.DeleteImpact(ctx, owner, pA, false)
		if err != nil {
			t.Fatal(err)
		}
		if err := space.DeleteEntryWithImpact(ctx, owner, pA, "", true, imp.ImpactToken, nil); err != nil {
			t.Fatal(err)
		}

		w := newWorld(t)
		w.history = convdomain.History{Rows: []convdomain.Row{{
			No: 1, Branch: "b1", At: at,
			Node: wire.Node{
				ID: "n1", Role: wire.RoleUser,
				Parts: wire.Parts{
					wire.Image{Key: meta.Key, FileID: string(vA.FileID), Mime: "image/png"},
					wire.Image{Key: meta.Key, FileID: string(vB.FileID), Mime: "image/png"},
				},
			},
		}}}
		mux := http.NewServeMux()
		d := &deps{
			rows:     fakeRows{w},
			branches: w.branches,
			pin:      fakePin{w},
			del:      fakeDelete{w},
			owners:   fakeOwners{w},
			presets:  fakePresets{w},
			items:    fakeItems{w},
			models:   fakeModels{w},
			files:    keys,
			inline:   keys,
			refs:     keys.Refs(),
			registry: wire.NewRegistry(),
			log:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		}
		d.register(mux)
		req := httptest.NewRequest(http.MethodGet, "/v1/sessions/b1", nil)
		req = req.WithContext(identity.WithPrincipal(req.Context(), kernel.Principal{Owner: owner}))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /v1/sessions/b1 = %d %s", rec.Code, rec.Body.String())
		}
		var resp struct {
			Messages []struct {
				In []struct {
					Image *struct {
						URL        *string        `json:"url"`
						Base64Data *string        `json:"base64data"`
						Extra      map[string]any `json:"extra"`
					} `json:"image"`
				} `json:"user_input_multi_content"`
			} `json:"messages"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		parts := resp.Messages[0].In
		if len(parts) != 2 || parts[0].Image == nil || parts[1].Image == nil {
			t.Fatalf("unexpected parts: %+v", parts)
		}
		if parts[0].Image.URL != nil || parts[0].Image.Base64Data != nil || parts[0].Image.Extra["deleted"] != true {
			t.Fatalf("deleted A part = %+v, want deleted=true and nil url/base64", parts[0].Image)
		}
		if parts[1].Image.URL == nil || *parts[1].Image.URL == "" || parts[1].Image.Extra["deleted"] != nil {
			t.Fatalf("live B part = %+v, want signed url and no deleted flag", parts[1].Image)
		}
	})
}
