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
	"time"

	agentapp "github.com/mochyai/mochy/internal/agent/app"
	agentdomain "github.com/mochyai/mochy/internal/agent/domain"
	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/kernel"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/resourceuri"
	runapp "github.com/mochyai/mochy/internal/run/app"
	loop "github.com/mochyai/mochy/internal/run/app/loop"
	"github.com/mochyai/mochy/internal/run/domain"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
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

func testRunConfigSnapshot(t *testing.T, mode agentdomain.Mode, tools []string) domain.ConfigSnapshot {
	t.Helper()
	tTrue := true
	body, err := agentapp.EncodeRunConfig(agentdomain.RunConfig{
		Mode:       mode,
		Model:      "m-vision",
		ToolGroups: tools,
		ModelFacts: agentdomain.ModelFacts{
			In:            []modeldomain.Modality{modeldomain.ModalityText, modeldomain.ModalityImage},
			Out:           []modeldomain.Modality{modeldomain.ModalityText},
			SupportsTools: &tTrue,
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return domain.ConfigSnapshot{Body: body, Mode: mode, FgWindow: time.Minute}
}

func TestAdmitAndSendNowPixelExemptionFollowsCloudPullCapability(t *testing.T) {
	t.Parallel()
	keyBomb := "u/" + string(owner) + "/images/uploaded/bomb2.png"
	keyCorrupt := "u/" + string(owner) + "/images/uploaded/corrupt2.png"
	pixErr := &filesdomain.ImagePixelsError{Width: 9000, Height: 9000, Limit: filesdomain.MaxDecodePixels}

	oneRig(t, func(t *testing.T, r *rig) {
		spy := &spyProbeKeys{errs: map[string]error{
			keyBomb:    pixErr,
			keyCorrupt: filesdomain.ErrImageDecode,
		}}

		// 1. Agent + GroupFS + WithCloudSpace(true) admits >64M-pixel stored image,
		//    while corrupt stored image and inline base64 pixel bomb are still rejected.
		r.config = testRunConfigSnapshot(t, agentdomain.ModeAgent, []string{toolsdomain.GroupFS})
		admPull := r.imageAdmission(spy, textOnly{}, runapp.WithCloudSpace(true))
		admitted, err := admPull.AdmitRun(ctx, p1, runapp.AdmitRunInput{
			Target:  domain.NewTree(),
			Key:     "k-pull-bomb",
			Message: withImages(keyImage(keyBomb)),
		})
		if err != nil {
			t.Fatalf("AdmitRun(agent+fs+cloudSpace, >64M stored) = %v, want admit", err)
		}
		if _, err := admPull.AdmitRun(ctx, p1, runapp.AdmitRunInput{
			Target:  domain.NewTree(),
			Key:     "k-pull-corrupt",
			Message: withImages(keyImage(keyCorrupt)),
		}); !errors.Is(err, domain.ErrImageCorrupt) {
			t.Fatalf("AdmitRun(corrupt) = %v, want ErrImageCorrupt", err)
		}
		bombPart := imageOf(map[string]string{
			"base64data": base64.StdEncoding.EncodeToString(makePNGHeaderBomb(t, 9000, 9000)),
			"mime_type":  "image/png",
		})
		if _, err := admPull.AdmitRun(ctx, p1, runapp.AdmitRunInput{
			Target:  domain.NewTree(),
			Key:     "k-pull-b64-bomb",
			Message: withImages(bombPart),
		}); !errors.Is(err, domain.ErrImagePixelsTooLarge) {
			t.Fatalf("AdmitRun(agent+fs+cloudSpace, inline base64 >64M) = %v, want ErrImagePixelsTooLarge", err)
		}

		// 2. SendNow into active Agent+fs run also allows >64M-pixel stored image.
		snPull := runapp.NewSendNow(admPull)
		if _, err := snPull.Do(ctx, p1, runapp.SendInput{
			Branch:  admitted.Branch,
			Key:     "k-sn-pull-bomb",
			Message: withImages(keyImage(keyBomb)),
		}); err != nil {
			t.Fatalf("SendNow(agent+fs+cloudSpace, >64M stored) = %v, want admit", err)
		}

		// 3. Desktop (WithCloudSpace(false)) still rejects >64M-pixel stored image even with GroupFS.
		admDesk := r.imageAdmission(spy, textOnly{}, runapp.WithCloudSpace(false))
		if _, err := admDesk.AdmitRun(ctx, p1, runapp.AdmitRunInput{
			Target:  domain.NewTree(),
			Key:     "k-desk-bomb",
			Message: withImages(keyImage(keyBomb)),
		}); !errors.Is(err, domain.ErrImagePixelsTooLarge) {
			t.Fatalf("AdmitRun(desktop, >64M stored) = %v, want ErrImagePixelsTooLarge", err)
		}

		// 4. Chat mode and Agent without GroupFS still reject >64M-pixel stored image,
		//    and SendNow into an active non-fs run also rejects it.
		r.config = testRunConfigSnapshot(t, agentdomain.ModeChat, nil)
		if _, err := admPull.AdmitRun(ctx, p1, runapp.AdmitRunInput{
			Target:  domain.NewTree(),
			Key:     "k-chat-bomb",
			Message: withImages(keyImage(keyBomb)),
		}); !errors.Is(err, domain.ErrImagePixelsTooLarge) {
			t.Fatalf("AdmitRun(chat, >64M stored) = %v, want ErrImagePixelsTooLarge", err)
		}

		hiMsg, err := msg.UserInput(wire.Parts{wire.Text{Text: "hi"}})
		if err != nil {
			t.Fatal(err)
		}
		chatActive, err := admPull.AdmitRun(ctx, p1, runapp.AdmitRunInput{
			Target:  domain.NewTree(),
			Key:     "k-chat-active",
			Message: hiMsg,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := snPull.Do(ctx, p1, runapp.SendInput{
			Branch:  chatActive.Branch,
			Key:     "k-sn-chat-bomb",
			Message: withImages(keyImage(keyBomb)),
		}); !errors.Is(err, domain.ErrImagePixelsTooLarge) {
			t.Fatalf("SendNow(active chat, >64M stored) = %v, want ErrImagePixelsTooLarge", err)
		}

		// 5. Busy Chat branch: queueing an ordinary Chat turn followed by an
		//    Agent+fs >64M-pixel turn marks the over-pixel turn Isolated + Queued
		//    (run_end) so wake never batches it into the earlier Chat turn and
		//    always runs it alone under its own Agent+fs config.
		qChat, err := admPull.Send(ctx, p1, runapp.SendInput{
			Branch:  chatActive.Branch,
			Key:     "k-q-chat",
			Message: hiMsg,
		})
		if err != nil || !qChat.Queued {
			t.Fatalf("Send(busy chat, text) = (%+v, %v), want queued", qChat, err)
		}
		r.config = testRunConfigSnapshot(t, agentdomain.ModeAgent, []string{toolsdomain.GroupFS})
		qBomb, err := admPull.Send(ctx, p1, runapp.SendInput{
			Branch:  chatActive.Branch,
			Key:     "k-q-agent-bomb",
			Message: withImages(keyImage(keyBomb)),
		})
		if err != nil || !qBomb.Queued {
			t.Fatalf("Send(busy chat, agent+fs >64M stored) = (%+v, %v), want queued", qBomb, err)
		}
		itBomb := pendingItem(t, r, chatActive.Branch, qBomb.Item)
		if !itBomb.Content().Isolated || itBomb.Delivery() != inboxdomain.DeliverRunEnd {
			t.Fatalf("queued >64M item = (isolated=%v, delivery=%s), want isolated run_end", itBomb.Content().Isolated, itBomb.Delivery())
		}
		// Finish active Chat run and wake twice: first wake claims ONLY qChat,
		// second wake claims ONLY qBomb with its Agent+fs config.
		finishRun := func(runID kernel.RunID) {
			t.Helper()
			lease := steal(t, r.fx, kernel.WriterKey(chatActive.Branch), "")
			r.attempt(t, runapp.Attempt{Run: runID, Lease: lease})
			release(t, r.fx, lease)
		}
		finishRun(chatActive.Run)
		wakes := runapp.NewWakes(admPull, r.Stores.Inbox)
		job := runapp.WakeJob{Kind: runapp.WakeBranch, Owner: owner, Branch: chatActive.Branch}
		if err := wakes.WakeOnFacts(ctx, job, "w1"); err != nil {
			t.Fatalf("wake 1 = %v", err)
		}
		w1, err := r.Runs.Active(ctx, chatActive.Branch)
		if err != nil || w1 == nil {
			t.Fatalf("active after wake 1 = (%v, %v)", w1, err)
		}
		if w1.Config.Mode != agentdomain.ModeChat {
			t.Fatalf("wake 1 config mode = %q, want chat (must not absorb isolated agent bomb)", w1.Config.Mode)
		}
		// qBomb must still be pending!
		if pending := pendingItem(t, r, chatActive.Branch, qBomb.Item); pending.ID() != inboxdomain.ItemID(qBomb.Item) {
			t.Fatalf("isolated >64M item missing after wake 1: %+v", pending)
		}
		finishRun(w1.ID)
		if err := wakes.WakeOnFacts(ctx, job, "w2"); err != nil {
			t.Fatalf("wake 2 = %v", err)
		}
		w2, err := r.Runs.Active(ctx, chatActive.Branch)
		if err != nil || w2 == nil {
			t.Fatalf("active after wake 2 = (%v, %v)", w2, err)
		}
		if w2.Config.Mode != agentdomain.ModeAgent {
			t.Fatalf("wake 2 config mode = %q, want agent", w2.Config.Mode)
		}
	})
}
