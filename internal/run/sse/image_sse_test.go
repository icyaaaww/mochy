package sse

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/mochyai/mochy/internal/resourceuri"
	"github.com/mochyai/mochy/internal/runevent"
)

// A model image and a tool result's images leave as clients see them: the
// stored key as s3_key and a signed url, the stored places as ref and
// source_ref, and the origin_key that merges a copy with its original; a
// tool result keeps its image_gen display; RUN_STARTED carries the run's
// image parameters.
func TestNativeSSEImageMetadataAndRunStartedImageParams(t *testing.T) {
	t.Parallel()
	enc := &encoder{
		sign: func(key string) (string, error) { return "/signed/" + key, nil },
	}

	ev, err := runevent.NewCustom(runevent.ImageContentName, runevent.ImageContent{MessageID: "n1",
		ShownImage: runevent.ShownImage{MIMEType: "image/png", Key: "u/o1/gen.png",
			Attach: resourceuri.AttachmentRef{Node: "n1", Index: 0}}})
	if err != nil {
		t.Fatal(err)
	}
	signed, err := enc.signCustom(ev)
	if err != nil {
		t.Fatalf("signCustom = %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(signed.Value, &got); err != nil {
		t.Fatal(err)
	}
	if got["url"] != "/signed/u/o1/gen.png" || got["s3_key"] != "u/o1/gen.png" || got["key"] != nil || got["attach"] != nil ||
		got["ref"] != "attachment:/n1/0" || got["origin_key"] != "key:u/o1/gen.png" || got["messageId"] != "n1" {
		t.Fatalf("signed image_content = %v", got)
	}

	metaEv, err := runevent.NewCustom(runevent.ToolResultMetadataName, map[string]any{
		"tool_call_id": "tc1",
		"image_gen":    map[string]any{"model": "img-a", "prompt": "forest"},
		"images": []runevent.ShownImage{{MIMEType: "image/png", Key: "u/o1/tool.png",
			Attach: resourceuri.AttachmentRef{Node: "t1", Index: 0}, Source: resourceuri.AttachmentRef{Node: "n1", Index: 0},
			OriginBlobKey: "u/o1/gen.png"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	signedMeta, err := enc.signCustom(metaEv)
	if err != nil {
		t.Fatalf("signCustom metadata = %v", err)
	}
	var meta map[string]any
	if err := json.Unmarshal(signedMeta.Value, &meta); err != nil {
		t.Fatal(err)
	}
	imgs := meta["images"].([]any)
	img0 := imgs[0].(map[string]any)
	if img0["url"] != "/signed/u/o1/tool.png" || img0["s3_key"] != "u/o1/tool.png" || img0["ref"] != "attachment:/t1/0" ||
		img0["source_ref"] != "attachment:/n1/0" || img0["origin_key"] != "key:u/o1/gen.png" ||
		img0["source"] != nil || img0["origin"] != nil {
		t.Fatalf("signed metadata image = %v", img0)
	}
	if meta["image_gen"] == nil {
		t.Fatalf("signed metadata dropped image_gen: %v", meta)
	}

	// An image whose key does not sign still shows, with its identity and
	// no url.
	enc.sign = func(string) (string, error) { return "", errors.New("cannot sign") }
	failed, err := enc.signCustom(ev)
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	if err := json.Unmarshal(failed.Value, &got); err != nil {
		t.Fatal(err)
	}
	if _, has := got["url"]; has || got["s3_key"] != "u/o1/gen.png" || got["ref"] != "attachment:/n1/0" {
		t.Fatalf("unsigned image_content = %v", got)
	}

	s := startedMeta{
		Thread:      "t1",
		Run:         "r1",
		Session:     "b1",
		Model:       "img-a",
		ImageParams: &runevent.ImageParams{AspectRatio: "16:9", Resolution: "2K", N: 2},
	}
	frame := s.event(Plan{})
	raw, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	var startedMap map[string]any
	if err := json.Unmarshal(raw, &startedMap); err != nil {
		t.Fatal(err)
	}
	ipRaw, err := json.Marshal(startedMap["imageParams"])
	if err != nil {
		t.Fatal(err)
	}
	if string(ipRaw) != `{"aspectRatio":"16:9","n":2,"resolution":"2K"}` {
		t.Fatalf("RUN_STARTED.imageParams = %s", ipRaw)
	}
	if p3 := started3(frame); p3.Metadata[metaImageParams] != s.ImageParams {
		t.Fatalf("profile 3 RUN_STARTED metadata = %v, want %s", p3.Metadata, metaImageParams)
	}
}
