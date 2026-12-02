package tool

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestTriBool(t *testing.T) {
	cases := []struct {
		in   Tri
		want bool
	}{{Unset, false}, {Yes, true}, {No, false}}
	for _, c := range cases {
		if got := c.in.Bool(); got != c.want {
			t.Errorf("Tri(%d).Bool() = %v, want %v", c.in, got, c.want)
		}
	}
}

func TestPersistedValuesRoundTrip(t *testing.T) {
	cases := []struct {
		name string
		v    any
		json string
	}{
		{"deferred", &Deferred{Kind: DeferBackground, Exec: "e1", Pos: Pos{Path: "n1", Round: 2, Index: 1}, Handle: []byte("h")},
			`{"kind":"background","exec":"e1","pos":{"Path":"n1","Round":2,"Index":1},"handle":"aA=="}`},
		{"selection", &Selection{Mode: "agent", Groups: []string{"fs"}, Skills: []string{"s"}},
			`{"mode":"agent","groups":["fs"],"skills":["s"]}`},
		{"selection_image", &Selection{Mode: "agent", Groups: []string{"image"}, MainAcceptsImages: true, ImageModel: "img-1"},
			`{"mode":"agent","groups":["image"],"main_accepts_images":true,"image_model":"img-1"}`},
		{"progress", &Progress{Done: 1, Total: 2, Bytes: 3}, `{"done":1,"total":2,"bytes":3,"total_bytes":0}`},
		{"spill", &SpillRef{Path: "/tmp/x", Bytes: 9}, `{"path":"/tmp/x","bytes":9}`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			b, err := json.Marshal(c.v)
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != c.json {
				t.Fatalf("encode = %s, want %s", b, c.json)
			}
			back := reflect.New(reflect.TypeOf(c.v).Elem()).Interface()
			if err := json.Unmarshal(b, back); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(back, c.v) {
				t.Fatalf("decode = %+v, want %+v", back, c.v)
			}
		})
	}
}
