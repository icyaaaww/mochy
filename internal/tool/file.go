package tool

// FileState is a file version a Read, Edit or Write call observed in a
// world. It records a version, not a claim that every byte was read.
// Truncated marks a Read from line 1 without limit that was cut short: its
// version still backs change notices but not Edit or Write. ReadOffset and
// ReadLimit are the range a Read asked for (0 for other calls). Invalid
// voids every earlier baseline of the path, as after an unconfirmed write.
// Source is the call id of the result that carried it.
type FileState struct {
	World      string `json:"world"`
	Path       string `json:"path"`
	Version    string `json:"version,omitempty"`
	Truncated  bool   `json:"truncated,omitzero"`
	ReadOffset int    `json:"read_offset,omitzero"`
	ReadLimit  int    `json:"read_limit,omitzero"`
	Invalid    bool   `json:"invalid,omitzero"`
	Source     string `json:"source,omitempty"`
}

// FileNotice is a delivered change notice: the file at Path moved from
// Baseline to Version. A notice informs the model; it never authorizes a
// write.
type FileNotice struct {
	World    string `json:"world"`
	Path     string `json:"path"`
	Baseline string `json:"baseline"`
	Version  string `json:"version"`
	Text     string `json:"text"`
	Source   string `json:"source,omitempty"`
}

// FileContext is what the model can currently see of files: the states of
// the file tool results still in its context, in call order, the call ids
// of those results, and the notices delivered.
type FileContext struct {
	States  []FileState
	Visible map[string]bool
	Notices []FileNotice
}

// FileResult is one visible file tool result: its call id, the state it
// recorded, if any, and the notices it delivered.
type FileResult struct {
	CallID  string
	State   *FileState
	Notices []FileNotice
}

// Collect builds a FileContext from results given in call order. Parallel
// calls keep that order whatever order they completed in. A result with no
// CallID contributes only its notices.
func Collect(results []FileResult) *FileContext {
	fc := &FileContext{Visible: make(map[string]bool)}
	for _, r := range results {
		fc.Notices = append(fc.Notices, r.Notices...)
		if r.CallID == "" {
			continue
		}
		fc.Visible[r.CallID] = true
		if r.State != nil {
			s := *r.State
			s.Source = r.CallID
			fc.States = append(fc.States, s)
		}
	}
	return fc
}
