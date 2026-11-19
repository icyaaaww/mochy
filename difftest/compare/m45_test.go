package compare

import (
	"strings"
	"testing"
)

// TestRegistryM45 checks the two differences M45 registers against the
// shapes the goldens hold: they are set aside, nothing else is.
func TestRegistryM45(t *testing.T) {
	const owner = "0123456789abcdef0123456789abcdef"
	const einoOld = `{"http":[{"body":{"messages":[{"id":"<id1>"},{"id":"<id2>","extra":{"_eino_msg_id":"<id3>","k":"v"}}]}}],
		"streams":{"chat":[{"event":{"type":"TEXT_MESSAGE_START","messageId":"<id4>"}}]}}`
	const keyOld = `{"http":[{"body":{"s3_key":"u/pixel.png","url":"http://h/files/u/pixel.png","base64data":"AA=="}}]}`
	tests := []struct {
		name       string
		registry   []Intended
		old, new   string
		wantDiffs  []string
		wantMarked int
	}{
		{"eino id missing in the new server does not shift later ids", Registry, einoOld,
			`{"http":[{"body":{"messages":[{"id":"<id1>"},{"id":"<id2>","extra":{"k":"v"}}]}}],
			"streams":{"chat":[{"event":{"type":"TEXT_MESSAGE_START","messageId":"<id3>"}}]}}`,
			nil, 1},
		{"eino id unregistered is reported", nil, einoOld,
			`{"http":[{"body":{"messages":[{"id":"<id1>"},{"id":"<id2>","extra":{"k":"v"}}]}}],
			"streams":{"chat":[{"event":{"type":"TEXT_MESSAGE_START","messageId":"<id3>"}}]}}`,
			[]string{`http[0] body.messages[1].extra._eino_msg_id: old "<id2>", new <missing>`,
				`streams/chat[0] event.messageId: old "<id4>", new "<id3>"`}, 0},
		{"eino id with another value in the new server is reported", Registry,
			`{"http":[{"body":{"extra":{"_eino_msg_id":"<id1>"}}}]}`,
			`{"http":[{"body":{"extra":{"_eino_msg_id":"x"}}}]}`,
			[]string{`http[0] body.extra._eino_msg_id: old "<id1>", new "x"`}, 0},
		{"other extra missing in the new server is reported", Registry,
			`{"http":[{"body":{"extra":{"_eino_msg_id":"<id1>","answerer":"m"}}}]}`,
			`{"http":[{"body":{"extra":{}}}]}`,
			[]string{`http[0] body.extra.answerer: old "m", new <missing>`}, 1},
		{"owner segment in keys and urls is set aside", Registry, keyOld,
			`{"http":[{"body":{"s3_key":"u/` + owner + `/pixel.png","url":"http://h/files/u/` + owner + `/pixel.png","base64data":"AA=="}}]}`,
			nil, 2},
		{"owner segment unregistered is reported", nil, keyOld,
			`{"http":[{"body":{"s3_key":"u/` + owner + `/pixel.png","url":"http://h/files/u/pixel.png","base64data":"AA=="}}]}`,
			[]string{`http[0] body.s3_key: old "u/pixel.png", new "u/` + owner + `/pixel.png"`}, 0},
		{"rest of the key differing is reported", Registry, keyOld,
			`{"http":[{"body":{"s3_key":"u/` + owner + `/images/uploaded/x.png","url":"http://h/files/u/pixel.png","base64data":"AA=="}}]}`,
			[]string{`http[0] body.s3_key: old "u/pixel.png", new "u/` + owner + `/images/uploaded/x.png"`}, 0},
		{"segment that is not an owner id is reported", Registry, keyOld,
			`{"http":[{"body":{"s3_key":"u/someone/pixel.png","url":"http://h/files/u/pixel.png","base64data":"AA=="}}]}`,
			[]string{`http[0] body.s3_key: old "u/pixel.png", new "u/someone/pixel.png"`}, 0},
		{"difference beside an owner segment is reported", Registry, keyOld,
			`{"http":[{"body":{"s3_key":"u/` + owner + `/pixel.png","url":"http://h/files/u/pixel.png"}}]}`,
			[]string{`http[0] body.base64data: old "AA==", new <missing>`}, 1},
		{"owner segment behind an id shifted by a dropped eino id", Registry,
			`{"http":[{"extra":{"_eino_msg_id":"<id1>"},"s3_key":"u/images/uploaded/<id2>.png"}]}`,
			`{"http":[{"extra":{},"s3_key":"u/` + owner + `/images/uploaded/<id1>.png"}]}`,
			nil, 2},
		{"renumbering keeps which ids are the same", Registry,
			`{"http":[{"a":"<id1>","b":"<id1>"}]}`,
			`{"http":[{"a":"<id1>","b":"<id2>"}]}`,
			[]string{`http[0] b: old "<id1>", new "<id2>"`}, 0},
		{"placeholders in map keys and text are renumbered alike", Registry,
			`{"http":[{"body":{"extra":{"_eino_msg_id":"<id1>"},"activities":{"<id2>":{"t":"see <id2>"}}}}]}`,
			`{"http":[{"body":{"extra":{},"activities":{"<id1>":{"t":"see <id1>"}}}}]}`,
			nil, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, n := decodeTranscript(t, tt.old), decodeTranscript(t, tt.new)
			ao, an, marked := ApplyIntended(tt.registry, o, n)
			if len(marked) != tt.wantMarked {
				t.Errorf("marked %d (%v), want %d", len(marked), marked, tt.wantMarked)
			}
			diffs := Transcripts(ao, an)
			if len(diffs) != len(tt.wantDiffs) {
				t.Fatalf("diffs:\n%s\nwant %q", Report(diffs), tt.wantDiffs)
			}
			for i, d := range diffs {
				if want := escapeAngles.Replace(tt.wantDiffs[i]); d.String() != want {
					t.Errorf("diff %d = %s, want %s", i, d, want)
				}
			}
		})
	}
}

// escapeAngles writes a placeholder as show prints it.
var escapeAngles = strings.NewReplacer(`"<id`, `"\u003cid`, `>"`, `\u003e"`)
