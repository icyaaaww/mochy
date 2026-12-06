package wire

import (
	"encoding/json"
	"testing"
)

// The leaf rule of code:conversation#14 (old branch_repo.go:47-54): main's
// tail is msg = main:3.
func TestLeafRule(t *testing.T) {
	msg := NodeRef{"main", 3}
	main := BranchTip{Branch: "main", Tail: msg}
	cases := []struct {
		name  string
		other BranchTip
		leaf  bool
	}{
		{"idle empty branch on msg", BranchTip{Branch: "e", ForkAt: msg}, true},
		{"running empty branch on msg", BranchTip{Branch: "e", ForkAt: msg, Running: true}, false},
		{"grown branch on msg", BranchTip{Branch: "g", ForkAt: msg, Tail: NodeRef{"g", 2}}, false},
		{"grown branch from the middle", BranchTip{Branch: "g", ForkAt: NodeRef{"main", 2}, Tail: NodeRef{"g", 2}}, true},
		{"running branch from the middle", BranchTip{Branch: "g", ForkAt: NodeRef{"main", 2}, Running: true}, true},
	}
	for _, c := range cases {
		tips := []BranchTip{main, c.other}
		if got := IsLeaf(tips, main); got != c.leaf {
			t.Errorf("%s: main leaf = %v, want %v", c.name, got, c.leaf)
		}
		if !IsLeaf(tips, c.other) {
			t.Errorf("%s: the other branch is not a leaf", c.name)
		}
	}
	// An empty branch is a leaf even when a sibling grows at its fork point.
	empty := BranchTip{Branch: "e", ForkAt: msg}
	grown := BranchTip{Branch: "g", ForkAt: msg, Tail: NodeRef{"g", 2}}
	if !IsLeaf([]BranchTip{main, empty, grown}, empty) {
		t.Error("empty sibling of a grown branch is not a leaf")
	}
	if GrowsFrom([]BranchTip{grown}, msg, "g") {
		t.Error("a branch grows from its own fork point for itself")
	}
}

func TestIsNotice(t *testing.T) {
	for _, c := range []struct {
		display string
		want    bool
	}{
		{``, false},
		{`{"system_reminder":true,"source":"task","status":"done"}`, true},
		{`{"system_reminder":false}`, false},
		{`{"ask_user_question":{"status":"answered"}}`, false},
		{`not json system_reminder`, false},
		// The old system wrote the reminder object itself.
		{`{"system_reminder":{"type":"background_task","task_id":"t1"}}`, true},
		{`{"system_reminder":null}`, false},
		{`{"system_reminder":"yes"}`, false},
	} {
		if got := IsNotice(json.RawMessage(c.display)); got != c.want {
			t.Errorf("IsNotice(%s) = %v, want %v", c.display, got, c.want)
		}
	}
}

func TestMonitorNoticeID(t *testing.T) {
	for _, c := range []struct {
		display string
		want    string
	}{
		{``, ""},
		{`{"system_reminder":{"type":"monitor","monitor_id":"m0123","status":"fired"}}`, "m0123"},
		{`{"system_reminder":{"type":"background_task","task_id":"t1"}}`, ""},
		{`{"system_reminder":true,"source":"monitor:m1"}`, ""},
		{`not json "monitor"`, ""},
	} {
		if got := MonitorNoticeID(json.RawMessage(c.display)); got != c.want {
			t.Errorf("MonitorNoticeID(%s) = %q, want %q", c.display, got, c.want)
		}
	}
}

// Payloads stored before No, Responder, Turn, AtNo and the Origin responder
// fields existed decode with those fields zero.
func TestOldPayloadsDecodeZero(t *testing.T) {
	node, err := Upcast(RawEntry{Type: EntryType{KindNode, 1},
		Body: json.RawMessage(`{"id":"n2","role":"assistant","parts":[{"t":"text","text":"ok"}],"origin":{"run":"r1"}}`)})
	if err != nil {
		t.Fatal(err)
	}
	if o := node.(Node).Origin; o != (Origin{Run: "r1"}) {
		t.Errorf("origin = %+v", o)
	}
	f, err := UpcastFact(RawEntry{Type: EntryType{KindMessageCommitted, 1},
		Body: json.RawMessage(`{"tree":"t","branch":"b","from":2,"to":2,"nodes":[{"node":"n1","role":"user","visible":true}]}`)})
	if err != nil {
		t.Fatal(err)
	}
	n := f.(MessageCommitted).Nodes[0]
	if n.No != 0 || n.Responder != nil || n.Turn {
		t.Errorf("committed node = %+v", n)
	}
	f, err = UpcastFact(RawEntry{Type: EntryType{KindBranchForked, 1},
		Body: json.RawMessage(`{"owner":"o","tree":"t","branch":"b1","parent":"b0","at":{"branch":"b0","seq":3},"kind":"user","origin":"user"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if bf := f.(BranchForked); bf.AtNo != 0 || bf.At != (NodeRef{"b0", 3}) {
		t.Errorf("forked = %+v", bf)
	}
}
