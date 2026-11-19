package domain

// Event is a domain event. None is published as a fact yet: nothing
// consumes them (D-model-app-9).
type Event interface{ modelEvent() }

// ChannelEvent is the payload of every channel event; it never carries a key.
type ChannelEvent struct {
	Channel ChannelID
	Scope   Scope
	Version int
}

type (
	ChannelCreated      struct{ ChannelEvent }
	ChannelUpdated      struct{ ChannelEvent }
	ChannelKeyRotated   struct{ ChannelEvent }
	ChannelStateChanged struct {
		ChannelEvent
		State ChannelState
	}
	ChannelDeleted struct{ ChannelEvent }
)

type CatalogModelChanged struct {
	Model   ModelID
	Scope   Scope
	Version int
}

// BindingFormatsChecked records a binding whose explicit format subset must
// still be listed by its channel when the model is saved.
type BindingFormatsChecked struct {
	Channel ChannelID
	Formats FormatSet
}

func (ChannelCreated) modelEvent()        {}
func (ChannelUpdated) modelEvent()        {}
func (ChannelKeyRotated) modelEvent()     {}
func (ChannelStateChanged) modelEvent()   {}
func (ChannelDeleted) modelEvent()        {}
func (CatalogModelChanged) modelEvent()   {}
func (BindingFormatsChecked) modelEvent() {}
