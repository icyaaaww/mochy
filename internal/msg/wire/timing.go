package wire

// ContentSpan records the first and last substantive content, in Unix milliseconds.
// Previous is the last content before Start; later updates to an earlier bubble
// must not erase a separator that already opened another display unit.
type ContentSpan struct {
	Start    int64 `json:"start,omitzero"`
	End      int64 `json:"end,omitzero"`
	Previous int64 `json:"previous,omitzero"`
}

// ContentTiming follows display units, not tool completion or transport activity.
// Body covers text, thinking and images; each tool card begins once.
type ContentTiming struct {
	Body  ContentSpan            `json:"body,omitzero"`
	Tools map[string]ContentSpan `json:"tools,omitempty"`
}
