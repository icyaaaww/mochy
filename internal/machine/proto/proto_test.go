package proto

import (
	"errors"
	"reflect"
	"strconv"
	"testing"
)

func TestRoundTrip(t *testing.T) {
	msgs := []Message{
		{Type: TypeChallenge, Challenge: &Challenge{Nonce: []byte{1, 2}, Min: Version{1, 0}, Max: Version{1, 0}}},
		{Type: TypeHello, Hello: &Hello{MachineID: "m1", Version: Version{1, 0}, Capabilities: Capabilities{Exec: true, OS: "darwin"}, Sig: []byte{9}}},
		{Type: TypeWelcome, Welcome: &Welcome{Version: Version{1, 0}, Epoch: 3, MaxMessageBytes: MinMessageBytes}},
		{Type: TypeHello, Hello: &Hello{MachineID: "m1", Version: Version{1, 0}, Meta: Meta{Arch: "arm64"}, Open: []string{"c1"}}},
		{Type: TypeCall, Call: &Call{ID: "c1", Kind: "exec.run", Payload: []byte(`{}`), Headers: map[string][]string{"A": {"b"}}, Epoch: 3, TimeoutMS: 1000}},
		{Type: TypeCancel, Cancel: &Cancel{ID: "c1"}},
		{Type: TypeChunk, Chunk: &Chunk{ID: "c1", Epoch: 3, Seq: 1, Data: []byte("out")}},
		{Type: TypeChunk, Chunk: &Chunk{ID: "c1", Epoch: 3, Seq: 2, End: &End{Outcome: OutcomeFailed, Detail: "exit 1"}}},
		{Type: TypeAck, Ack: &Ack{ID: "c1", Seq: 2, Drop: true}},
		{Type: TypeClose, Close: &Close{Code: CloseReconnect}},
	}
	for _, m := range msgs {
		b, err := Marshal(m)
		if err != nil {
			t.Fatalf("marshal %s: %v", m.Type, err)
		}
		got, err := Unmarshal(b)
		if err != nil {
			t.Fatalf("unmarshal %s: %v", m.Type, err)
		}
		m.V = Current
		if !reflect.DeepEqual(got, m) {
			t.Fatalf("%s round trip:\n got %+v\nwant %+v", m.Type, got, m)
		}
	}
}

func TestUnmarshalRejects(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want error
	}{
		{"not json", `{`, ErrMalformed},
		{"other major", `{"v":{"major":2,"minor":0},"t":"cancel","cancel":{"id":"c"}}`, ErrVersion},
		{"unknown type", `{"v":{"major":1},"t":"teleport","cancel":{"id":"c"}}`, ErrMalformed},
		{"payload mismatch", `{"v":{"major":1},"t":"ack","cancel":{"id":"c"}}`, ErrMalformed},
		{"two payloads", `{"v":{"major":1},"t":"cancel","cancel":{"id":"c"},"ack":{"id":"c"}}`, ErrMalformed},
		{"chunk seq 0", `{"v":{"major":1},"t":"chunk","chunk":{"id":"c","epoch":1,"seq":0}}`, ErrMalformed},
		{"bad end", `{"v":{"major":1},"t":"chunk","chunk":{"id":"c","epoch":1,"seq":1,"end":{"outcome":"lost"}}}`, ErrMalformed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := Unmarshal([]byte(tt.in)); !errors.Is(err, tt.want) {
				t.Fatalf("got %v, want %v", err, tt.want)
			}
		})
	}
}

func TestNewerMinorIsRead(t *testing.T) {
	in := `{"v":{"major":1,"minor":7},"t":"cancel","cancel":{"id":"c","future":true},"extra":1}`
	m, err := Unmarshal([]byte(in))
	if err != nil || m.Cancel.ID != "c" || m.V.Minor != 7 {
		t.Fatalf("got %+v %v", m, err)
	}
}

// The frames are the wire contract with every installed daemon: a field
// renamed or retagged still round-trips through the same struct, so these
// pin the JSON itself, one frame of each kind a connection starts with.
func TestFramesAreFixed(t *testing.T) {
	for _, tt := range []struct {
		name string
		m    Message
		want string
	}{
		{"challenge", Message{Type: TypeChallenge, Challenge: &Challenge{Nonce: []byte{1, 2}, Min: Version{1, 0}, Max: Version{1, 4}}},
			`{"v":{"major":1,"minor":4},"t":"challenge","challenge":{"nonce":"AQI=","min":{"major":1,"minor":0},"max":{"major":1,"minor":4}}}`},
		{"hello", Message{Type: TypeHello, Hello: &Hello{MachineID: "m1", Version: Version{1, 0},
			Capabilities: Capabilities{Exec: true, FS: true, OS: "darwin", Arch: "arm64"}, Meta: Meta{Arch: "arm64"}, Sig: []byte{9}, Open: []string{"c1"}}},
			`{"v":{"major":1,"minor":4},"t":"hello","hello":{"machine_id":"m1","version":{"major":1,"minor":0},` +
				`"caps":{"exec":true,"fs":true,"os":"darwin","arch":"arm64"},"meta":{"arch":"arm64"},"sig":"CQ==","open":["c1"]}}`},
		{"welcome", Message{Type: TypeWelcome, Welcome: &Welcome{Version: Version{1, 0}, Epoch: 3, MaxMessageBytes: MinMessageBytes}},
			`{"v":{"major":1,"minor":4},"t":"welcome","welcome":{"version":{"major":1,"minor":0},"epoch":3,"max_message_bytes":` +
				strconv.Itoa(MinMessageBytes) + `}}`},
		{"call", Message{Type: TypeCall, Call: &Call{ID: "c1", Kind: "exec.run", Payload: []byte(`{}`), Epoch: 3, TimeoutMS: 1000}},
			`{"v":{"major":1,"minor":4},"t":"call","call":{"id":"c1","kind":"exec.run","payload":"e30=","epoch":3,"timeout_ms":1000}}`},
		{"close", Message{Type: TypeClose, Close: &Close{Code: CloseReconnect}},
			`{"v":{"major":1,"minor":4},"t":"close","close":{"code":"` + string(CloseReconnect) + `"}}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b, err := Marshal(tt.m)
			if err != nil {
				t.Fatal(err)
			}
			if string(b) != tt.want {
				t.Fatalf("frame changed:\n got %s\nwant %s", b, tt.want)
			}
		})
	}
}

func TestV10FramesUnmarshal(t *testing.T) {
	in := `{"v":{"major":1,"minor":0},"t":"hello","hello":{"machine_id":"m1","version":{"major":1,"minor":0},` +
		`"caps":{"exec":true,"fs":true,"os":"darwin","arch":"arm64"},"sig":"CQ=="}}`
	m, err := Unmarshal([]byte(in))
	if err != nil {
		t.Fatalf("Unmarshal 1.0 hello: %v", err)
	}
	if m.V != (Version{Major: 1, Minor: 0}) || m.Hello == nil || m.Hello.MachineID != "m1" {
		t.Fatalf("got %+v", m)
	}
}

func TestVersionAtLeast(t *testing.T) {
	v13 := Version{Major: 1, Minor: 3}
	v14 := Version{Major: 1, Minor: 4}
	v20 := Version{Major: 2, Minor: 0}
	if v13.AtLeast(v14) {
		t.Fatal("1.3 must not be AtLeast 1.4")
	}
	if !v14.AtLeast(v14) || !v14.AtLeast(v13) || !v20.AtLeast(v14) {
		t.Fatal("AtLeast failed monotonic checks")
	}
	if (Version{}).AtLeast(v14) {
		t.Fatal("zero version must not be AtLeast 1.4")
	}
}
