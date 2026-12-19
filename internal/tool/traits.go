package tool

// Tri is a yes/no trait that must be declared: its zero value Unset is
// rejected at registration, so a forgotten field cannot silently mean no.
type Tri uint8

const (
	Unset Tri = iota
	Yes
	No
)

// Bool reports whether t is Yes.
func (t Tri) Bool() bool { return t == Yes }

// Needs lists what a tool requires from its run. The zero value means it
// needs nothing.
type Needs struct {
	World bool `json:"world,omitempty"`
}

// Traits are the static properties of a tool. Defers is the kind of
// Deferred a parking tool returns, empty for ordinary tools. NoSpill tools bound their own results and are never saved
// to a file, so reading a saved result cannot save it again. EveryRun
// tools are in every run's set, chat mode included, whatever its groups:
// they act on what the conversation already has (its background tasks,
// its user), not on a capability a selection turns on. CompatVersion is the
// breaking schema compatibility version (0 is normalized to 1); bump it only
// on breaking parameter contract changes so active Epochs re-bake.
type Traits struct {
	Idempotent      Tri
	Yieldable       Tri
	ConcurrentSafe  Tri
	Needs           Needs
	Group           string
	Modes           []string
	Defers          DeferKind
	NoSpill         bool
	EveryRun        bool
	MainSessionOnly bool
	CompatVersion   int
}
