package domain

import (
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"testing"
)

func bin(n int, mime string) ImageInput {
	return ImageInput{Source: ImageBinary, Data: base64.StdEncoding.EncodeToString(make([]byte, n)), MIME: mime}
}

func key(k string) ImageInput { return ImageInput{Source: ImageKey, Key: k, MIME: "image/png"} }

func TestCheckImagesLimits(t *testing.T) {
	raw := base64.RawURLEncoding.EncodeToString([]byte{0xfb, 0xff, 0x01})
	cases := []struct {
		name string
		in   []ImageInput
		keys []string
		err  error
	}{
		{"four keys", []ImageInput{key("a"), key("b"), key("c"), key("d")}, []string{"a", "b", "c", "d"}, nil},
		{"five parts", []ImageInput{key("a"), key("b"), bin(1, "image/png"), key("c"), key("d")}, nil, ErrImageTooMany},
		{"binary at limit", []ImageInput{bin(MaxImageBytes, "image/jpeg")}, nil, nil},
		{"binary over limit", []ImageInput{bin(MaxImageBytes+1, "image/png")}, nil, ErrImageTooLarge},
		{"total at limit", []ImageInput{bin(MaxImageBytes, "image/png"), bin(MaxImageBytes, "image/png")}, nil, nil},
		{"total over limit", []ImageInput{bin(MaxImageBytes, "image/png"), bin(MaxImageBytes, "image/png"), bin(1, "image/png")}, nil, ErrImageTotalTooLarge},
		{"keys not counted in bytes", []ImageInput{bin(MaxImageBytes, "image/png"), bin(MaxImageBytes, "image/png"), key("a")}, []string{"a"}, nil},
		{"svg binary", []ImageInput{bin(1, "image/svg+xml")}, nil, ErrImageMIME},
		{"svg key", []ImageInput{{Source: ImageKey, Key: "a", MIME: "image/svg+xml"}}, nil, ErrImageMIME},
		{"mime required", []ImageInput{bin(1, "")}, nil, ErrImageMIMERequired},
		{"empty data", []ImageInput{{Source: ImageBinary, MIME: "image/png"}}, nil, ErrImageEmpty},
		{"empty key", []ImageInput{{Source: ImageKey, Key: " ", MIME: "image/png"}}, nil, ErrImageFormat},
		{"not base64", []ImageInput{{Source: ImageBinary, Data: "!!!", MIME: "image/png"}}, nil, ErrImageDecode},
		{"raw url base64", []ImageInput{{Source: ImageBinary, Data: raw, MIME: "image/gif"}}, nil, nil},
		{"data url mime", []ImageInput{{Source: ImageBinary, Data: "data:image/webp;base64,AAAA"}}, nil, nil},
		{"data url not base64", []ImageInput{{Source: ImageBinary, Data: "data:image/png,AAAA"}}, nil, ErrImageFormat},
		{"mime case", []ImageInput{bin(1, " IMAGE/PNG ")}, nil, nil},
		{"no source", []ImageInput{{}}, nil, ErrImageFormat},
		{"quotes need no key or type", []ImageInput{{Source: ImageQuote}, key("a"), {Source: ImageQuote}}, []string{"a"}, nil},
		{"a quote is a fifth image", []ImageInput{key("a"), key("b"), key("c"), key("d"), {Source: ImageQuote}}, nil, ErrImageTooMany},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			keys, err := CheckImages(c.in)
			if !errors.Is(err, c.err) || (c.err == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, c.err)
			}
			if !slices.Equal(keys, c.keys) {
				t.Fatalf("keys = %v, want %v", keys, c.keys)
			}
		})
	}
}

// Each refusal of the limits table is its own error, so compat gives each
// its own code.
func TestCheckImagesDistinctErrors(t *testing.T) {
	errs := []error{ErrImageTooMany, ErrImageTooLarge, ErrImageTotalTooLarge, ErrImageMIME}
	for i, a := range errs {
		for _, b := range errs[i+1:] {
			if errors.Is(a, b) || a.Error() == b.Error() {
				t.Fatalf("%v and %v are not distinct", a, b)
			}
		}
	}
}

func TestDecodedSizeStopsPastLimit(t *testing.T) {
	data := strings.Repeat("A", 4*(MaxImageBytes)) // 3*MaxImageBytes decoded
	n, err := decodedSize(data, MaxImageBytes)
	if err != nil || n <= MaxImageBytes || n > MaxImageBytes+32<<10 {
		t.Fatalf("decodedSize = %d, %v", n, err)
	}
}

func TestTargets(t *testing.T) {
	if f := ForkAtNo("t", 7); !f.Forks() || f.AtNo != 7 || f.Tree != "t" {
		t.Fatalf("ForkAtNo = %+v", f)
	}
	if f := ForkFromRoot("t"); !f.Forks() || !f.FromRoot {
		t.Fatalf("ForkFromRoot = %+v", f)
	}
	if r := Regenerate("b", "", 0); !r.Forks() || r.Kind != TargetRegenerate || r.Branch != "b" {
		t.Fatalf("Regenerate = %+v", r)
	}
	if ExistingBranch("b").Forks() || NewTree().Forks() {
		t.Fatal("existing branch or new tree forks")
	}
	if !ClientKeyed(KindRegenerate) {
		t.Fatal("regenerate is stopped by the client's key")
	}
}
