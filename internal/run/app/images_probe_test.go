package app_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"testing"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/run/domain"
)

type spyProbeKeys struct {
	ownKeys
	probed []string
	errs   map[string]error
}

func (k *spyProbeKeys) ProbeImage(ctx context.Context, o kernel.OwnerID, key string) (filesapp.ImageProbe, error) {
	k.probed = append(k.probed, key)
	if err, ok := k.errs[key]; ok {
		return filesapp.ImageProbe{}, err
	}
	return k.ownKeys.ProbeImage(ctx, o, key)
}

// makePNGHeaderBomb encodes a 1x1 PNG and patches its IHDR width/height and CRC
// so header decoders observe an oversized pixel count without allocating pixels.
func makePNGHeaderBomb(t *testing.T, w, h uint32) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewGray(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	binary.BigEndian.PutUint32(raw[16:20], w)
	binary.BigEndian.PutUint32(raw[20:24], h)
	binary.BigEndian.PutUint32(raw[29:33], crc32.ChecksumIEEE(raw[12:29]))
	return raw
}

func TestAdmitImageProbeDedupeQuoteSkipAndRejection(t *testing.T) {
	t.Parallel()
	keyA := "u/" + string(owner) + "/images/uploaded/a.png"
	keyBad := "u/" + string(owner) + "/images/uploaded/bad.png"
	keyBomb := "u/" + string(owner) + "/images/uploaded/bomb.png"
	keyQuoted := "u/" + string(owner) + "/images/uploaded/quoted.png"

	oneRig(t, func(t *testing.T, r *rig) {
		withModel(t, r)

		// Seed a historical message carrying keyQuoted on a branch.
		seed, err := r.admission().AdmitRun(ctx, p1, runapp.AdmitRunInput{
			Target:  domain.NewTree(),
			Key:     "seed-quote",
			Message: withImages(keyImage(keyQuoted)),
		})
		if err != nil {
			t.Fatalf("seed branch = %v", err)
		}
		ref := resourceuri.AttachmentRef{Node: loop.InputNodeID(inboxdomain.ItemIDFor(owner, "seed-quote"))}

		// Duplicate key in the same request is probed once, and the quoted attachment skips ProbeImage
		// even when ProbeImage would fail on keyQuoted.
		spy := &spyProbeKeys{errs: map[string]error{keyQuoted: filesdomain.ErrImageDecode}}
		dupAndQuote, err := msg.UserInput(wire.Parts{
			wire.Text{Text: "compare"},
			wire.Image{Key: keyA, Mime: "image/png"},
			wire.Image{Key: keyA, Mime: "image/png"},
			wire.Image{QuotedRef: ref},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.imageAdmission(spy, textOnly{}).Send(ctx, p1, runapp.SendInput{Branch: seed.Branch, Key: "k-dup-quote", Message: dupAndQuote}); err != nil {
			t.Fatalf("duplicate+quote send = %v", err)
		}
		if len(spy.probed) != 1 || spy.probed[0] != keyA {
			t.Fatalf("probed keys = %v, want [%s] once (skipping quoted %s)", spy.probed, keyA, keyQuoted)
		}

		// Corrupted stored key is rejected with ErrImageCorrupt.
		b2 := r.idle(t, "2").Branch
		spyBad := &spyProbeKeys{errs: map[string]error{keyBad: filesdomain.ErrImageDecode}}
		if _, err := r.imageAdmission(spyBad, textOnly{}).Send(ctx, p1, runapp.SendInput{Branch: b2, Key: "k-bad", Message: withImages(keyImage(keyBad))}); !errors.Is(err, domain.ErrImageCorrupt) {
			t.Fatalf("corrupt key err = %v, want ErrImageCorrupt", err)
		}

		// > 64M pixel bomb stored key is rejected with ErrImagePixelsTooLarge.
		spyBomb := &spyProbeKeys{errs: map[string]error{keyBomb: &filesdomain.ImagePixelsError{Width: 9000, Height: 9000, Limit: filesdomain.MaxDecodePixels}}}
		if _, err := r.imageAdmission(spyBomb, textOnly{}).Send(ctx, p1, runapp.SendInput{Branch: b2, Key: "k-bomb", Message: withImages(keyImage(keyBomb))}); !errors.Is(err, domain.ErrImagePixelsTooLarge) {
			t.Fatalf("pixel bomb key err = %v, want ErrImagePixelsTooLarge", err)
		}

		// Inline pixel bomb (9000x9000 PNG IHDR) is rejected with ErrImagePixelsTooLarge.
		bombPart := imageOf(map[string]string{
			"base64data": base64.StdEncoding.EncodeToString(makePNGHeaderBomb(t, 9000, 9000)),
			"mime_type":  "image/png",
		})
		if _, err := r.imageAdmission(ownKeys{}, textOnly{}).Send(ctx, p1, runapp.SendInput{Branch: b2, Key: "k-inline-bomb", Message: withImages(bombPart)}); !errors.Is(err, domain.ErrImagePixelsTooLarge) {
			t.Fatalf("inline pixel bomb err = %v, want ErrImagePixelsTooLarge", err)
		}
	})
}
