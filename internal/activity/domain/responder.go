package domain

import "slices"

// MaxResponders bounds Responders.
const MaxResponders = 4

// Responder is who wrote an assistant reply: a model, or in agent mode an
// agent (Agent "" for an unsaved one) running a model. Model is the
// catalog model the run named, Upstream the channel's model that served
// the reply ("" when not recorded).
type Responder struct {
	Agent    string
	Mode     string
	Model    string
	Upstream string
}

// ModeAgent is the Mode of a reply an agent wrote.
const ModeAgent = "agent"

// Served is the model the reply names: the upstream that served it, else
// the catalog model (the old reply's model column held the former).
func (r Responder) Served() string {
	if r.Upstream != "" {
		return r.Upstream
	}
	return r.Model
}

// Key is what makes two responders the same: an agent whatever model it
// ran, an unsaved agent per model, else the model (old Responder.Key over
// the model the reply names).
func (r Responder) Key() string {
	if r.Mode == ModeAgent {
		if r.Agent != "" {
			return "agent:" + r.Agent
		}
		return "agent-mode:" + r.Served()
	}
	return "model:" + r.Served()
}

// ResponderMark is a reply's responder at its message number. A branch
// keeps its own marks in order, a run of equal responders collapsed to its
// first: a fork cut anywhere inside the run still sees the same value.
type ResponderMark struct {
	No        int64
	Responder Responder
}

// addMark appends r at no unless the last mark already holds r.
func addMark(ms []ResponderMark, no int64, r Responder) []ResponderMark {
	if n := len(ms); n > 0 && ms[n-1].Responder == r {
		return ms
	}
	return append(slices.Clone(ms), ResponderMark{No: no, Responder: r})
}

// latestDistinct walks marks newest first, then inherited marks before them,
// and keeps the latest MaxResponders distinct responders, oldest first.
func latestDistinct(inherited, marks []ResponderMark) []Responder {
	out := make([]Responder, 0, MaxResponders)
	seen := map[string]bool{}
	take := func(ms []ResponderMark) bool {
		for i := len(ms) - 1; i >= 0; i-- {
			r := ms[i].Responder
			if !seen[r.Key()] {
				seen[r.Key()] = true
				out = append(out, r)
				if len(out) == MaxResponders {
					return false
				}
			}
		}
		return true
	}
	if take(marks) {
		take(inherited)
	}
	slices.Reverse(out)
	return out
}

// Responders is the path's latest distinct responders, oldest first: the
// branch's own replies, then what it inherited from its ancestors up to its
// fork point (code:conversation#17).
func Responders(e Entry) []Responder { return latestDistinct(e.Inherited, e.Marks) }

// inherit is what a branch forked at message number atNo inherits from
// parent: the ancestor and own responder marks of parent at or before atNo,
// with consecutive equal responders collapsed. A fork before the first
// message (atNo <= 0) has no prior replies and inherits nothing.
func inherit(parent Entry, atNo int64) []ResponderMark {
	if atNo <= 0 {
		return nil
	}
	inh := marksUpTo(parent.Inherited, atNo)
	own := marksUpTo(parent.Marks, atNo)
	if len(inh)+len(own) == 0 {
		return nil
	}
	out := make([]ResponderMark, 0, len(inh)+len(own))
	for _, m := range inh {
		if len(out) == 0 || out[len(out)-1].Responder != m.Responder {
			out = append(out, m)
		}
	}
	for _, m := range own {
		if len(out) == 0 || out[len(out)-1].Responder != m.Responder {
			out = append(out, m)
		}
	}
	return out
}

func marksUpTo(ms []ResponderMark, atNo int64) []ResponderMark {
	i := len(ms)
	for i > 0 && ms[i-1].No > atNo {
		i--
	}
	return ms[:i]
}
