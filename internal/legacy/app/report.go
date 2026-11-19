package app

import "github.com/mochyai/mochy/internal/kernel"

// Report is what an import wrote and what it could not. Problems are the
// items the new system refused, each failing alone.
type Report struct {
	Accounts []AccountReport `json:"accounts"`
	// SkippedUsers have no account in the new deployment's identity mode.
	SkippedUsers []string `json:"skipped_users,omitempty"`

	Trees       int `json:"trees"`
	FailedTrees int `json:"failed_trees"`
	Messages    int `json:"messages"`
	// Skipped are messages history does not keep (system messages).
	Skipped int `json:"skipped_messages"`
	// HiddenShown are hidden messages of a role no injection can have.
	HiddenShown int `json:"hidden_shown"`
	// AbortedCalls are calls left without a result that got one.
	AbortedCalls int `json:"aborted_calls"`
	Images       int `json:"images"`
	// MissingImages are images whose bytes neither the message nor the
	// old store held; a text note stands in for each.
	MissingImages int `json:"missing_images"`
	Compactions   int `json:"compactions"`
	// Uncompacted are compactions not kept: their branch is restored
	// whole and compacts again when a run needs it.
	Uncompacted int `json:"uncompacted"`

	Providers int `json:"providers"`
	// Unbound are machine channels written with no computer: pairings are
	// not imported, so each waits for the owner to choose the computer
	// paired again; routing skips it until then.
	Unbound       int `json:"unbound_channels"`
	Keys          int `json:"keys"`
	Models        int `json:"models"`
	Agents        int `json:"agents"`
	Usage         int `json:"usage_records"`
	MemoryOutputs int `json:"memory_outputs"`
	MemoryFiles   int `json:"memory_files"`
	// CloudFiles and CloudFolders are the old cloud space outside the
	// memory root: its objects and its empty-folder markers.
	CloudFiles   int `json:"cloud_files"`
	CloudFolders int `json:"cloud_folders"`
	Receipts     int `json:"receipts"`
	// Runs are the ended runs the list shows.
	Runs int `json:"runs"`

	Problems []Problem `json:"problems,omitempty"`
}

// AccountReport is one old user and the Owner it became; HashKept tells
// whether upstream keeps seeing the user's old hash.
type AccountReport struct {
	User     string         `json:"user"`
	Owner    kernel.OwnerID `json:"owner"`
	HashKept bool           `json:"hash_kept"`
}

type Problem struct {
	User string `json:"user"`
	Item string `json:"item"`
	Why  string `json:"why"`
}

func (r *Report) problem(user, item, why string) {
	r.Problems = append(r.Problems, Problem{User: user, Item: item, Why: why})
}

// Clean reports whether everything was written.
func (r *Report) Clean() bool { return len(r.Problems) == 0 && r.FailedTrees == 0 }
