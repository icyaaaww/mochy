package app_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"sync/atomic"
	"testing"

	"github.com/mochyai/mochy/internal/blob"
	"github.com/mochyai/mochy/internal/files/app"
	"github.com/mochyai/mochy/internal/files/domain"
)

type countingGetBlobs struct {
	app.Blobs
	gets atomic.Int64
}

func (b *countingGetBlobs) Get(ctx context.Context, key string, o blob.GetOpts) (io.ReadCloser, blob.Info, error) {
	b.gets.Add(1)
	return b.Blobs.Get(ctx, key, o)
}

func encodePNGForKeysTest(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 100, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestKeysReadForInlineLRUCacheAndLimits(t *testing.T) {
	runStore(t, func(t *testing.T, f *fx) {
		lim, err := domain.NewLimits(map[domain.Use]int64{domain.UseAttachment: 40 << 20, domain.UseEntry: 1 << 20}, pendingTTL)
		if err != nil {
			t.Fatal(err)
		}
		g, err := domain.NewGrantTable()
		if err != nil {
			t.Fatal(err)
		}
		cfg, err := app.NewConfig(lim, g, testPolicy)
		if err != nil {
			t.Fatal(err)
		}
		counting := &countingGetBlobs{Blobs: f.blobs}
		k := app.NewKeys(f.db, f.bind, counting, false, f.clock, cfg)

		raw := encodePNGForKeysTest(t, 64, 64)
		key, err := k.PutImage(f.ctx, user.Owner, "image/png", bytes.NewReader(raw))
		if err != nil {
			t.Fatal(err)
		}

		// First ReadForInline hits blob store.
		got1, mime1, err := k.ReadForInline(f.ctx, user.Owner, key, domain.MaxInlineFitBytes, false)
		if err != nil || mime1 != "image/png" || len(got1) == 0 {
			t.Fatalf("first ReadForInline = (%d bytes, %q, %v)", len(got1), mime1, err)
		}
		if counting.gets.Load() != 1 {
			t.Fatalf("blob gets after first call = %d, want 1", counting.gets.Load())
		}

		// Second call with identical params hits in-process LRU (0 extra blob Get calls).
		got2, mime2, err := k.ReadForInline(f.ctx, user.Owner, key, domain.MaxInlineFitBytes, false)
		if err != nil || mime2 != mime1 || !bytes.Equal(got1, got2) {
			t.Fatalf("second ReadForInline = (%d bytes, %q, %v)", len(got2), mime2, err)
		}
		if counting.gets.Load() != 1 {
			t.Fatalf("blob gets after cached call = %d, want 1", counting.gets.Load())
		}

		// Different fitting param (maxBytes or pureImage) misses cache and reads again.
		if _, _, err := k.ReadForInline(f.ctx, user.Owner, key, domain.MaxInlineBytes, false); err != nil {
			t.Fatal(err)
		}
		if counting.gets.Load() != 2 {
			t.Fatalf("blob gets after different maxBytes = %d, want 2", counting.gets.Load())
		}
		if _, _, err := k.ReadForInline(f.ctx, user.Owner, key, domain.MaxInlineBytes, true); err != nil {
			t.Fatal(err)
		}
		if counting.gets.Load() != 3 {
			t.Fatalf("blob gets after pureImage=true = %d, want 3", counting.gets.Load())
		}

		// Foreign owner cannot hit the LRU entry.
		if _, _, err := k.ReadForInline(f.ctx, other.Owner, key, domain.MaxInlineFitBytes, false); !errors.Is(err, domain.ErrForbiddenKey) {
			t.Fatalf("foreign ReadForInline = %v, want ErrForbiddenKey", err)
		}

		// Streaming ProbeImage succeeds on valid PNG and rejects corrupt data.
		probe, err := k.ProbeImage(f.ctx, user.Owner, key)
		if err != nil || probe.MIME != "image/png" || probe.Width != 64 || probe.Height != 64 {
			t.Fatalf("ProbeImage = (%+v, %v)", probe, err)
		}
		badKey, err := k.PutImage(f.ctx, user.Owner, "image/png", bytes.NewReader([]byte("\x89PNG\r\n\x1a\ncorrupt")))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := k.ProbeImage(f.ctx, user.Owner, badKey); !errors.Is(err, domain.ErrImageDecode) {
			t.Fatalf("ProbeImage(corrupt) = %v, want ErrImageDecode", err)
		}

		// Keys.Stat must detect when the underlying blob was deleted even though the DB row remains.
		if err := f.blobs.Delete(f.ctx, key); err != nil {
			t.Fatal(err)
		}
		if _, err := k.Stat(f.ctx, user.Owner, key); !errors.Is(err, blob.ErrNotFound) {
			t.Fatalf("Stat after blob deletion = %v, want blob.ErrNotFound", err)
		}
	})
}
