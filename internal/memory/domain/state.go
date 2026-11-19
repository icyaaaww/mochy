package domain

import (
	"encoding/binary"
	"encoding/hex"
	"strings"
	"time"
)

// Stage1Key names one stage-1 output by its source and the watermark it
// was extracted at: a consolidation's result is the keys it consolidated.
type Stage1Key struct {
	ThreadID        string `json:"thread"`
	SourceUpdatedAt int64  `json:"source_updated_at"`
}

// Stage1Result is one stage-1 job's output: the summary and slug the model
// returned.
type Stage1Result struct {
	Summary, Slug string
}

// Stage1Output is a stored stage-1 output with its source: what a
// consolidation selects and syncs.
type Stage1Output struct {
	ThreadID                    string
	SourceUpdatedAt             int64
	Summary, Slug               string
	GeneratedAt                 int64
	RolloutPath, CWD, GitBranch string
}

// Key is o's Stage1Key.
func (o Stage1Output) Key() Stage1Key {
	return Stage1Key{ThreadID: o.ThreadID, SourceUpdatedAt: o.SourceUpdatedAt}
}

// SourceMetadata locates a source; it is resolved from the conversation
// store, never trusted from a model.
type SourceMetadata struct{ ThreadID, RolloutPath, CWD, GitBranch string }

// Candidate is a session eligible for a stage-1 job, its watermark the
// session's last update in unix seconds.
type Candidate struct {
	Session, Thread string
	Watermark       int64
}

// Readiness is whether memory is ready for the version experiment: a
// valid summary and a consolidation of at least the minimum of sources.
type Readiness struct {
	Ready          bool
	MaxThreadCount int
	ValidSummary   bool
}

// uuid parses a canonical UUID; ok is false for any other text.
func uuid(s string) (id [16]byte, ok bool) {
	if len(s) != 36 || s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return id, false
	}
	b, err := hex.DecodeString(strings.ReplaceAll(s, "-", ""))
	if err != nil {
		return id, false
	}
	return [16]byte(b), true
}

// uuidTime is the time a time-based UUID carries.
func uuidTime(id [16]byte) (time.Time, bool) {
	switch id[6] >> 4 {
	case 7:
		ms := int64(binary.BigEndian.Uint64(append([]byte{0, 0}, id[:6]...)))
		return time.UnixMilli(ms), true
	case 1, 2, 6:
		var t uint64
		if id[6]>>4 == 6 {
			t = binary.BigEndian.Uint64(id[:8])
			t = t>>16<<12 | t&0x0fff
		} else {
			t = uint64(binary.BigEndian.Uint32(id[:4])) | uint64(binary.BigEndian.Uint16(id[4:6]))<<32 | uint64(binary.BigEndian.Uint16(id[6:8])&0x0fff)<<48
		}
		// 100ns intervals since 1582-10-15.
		const gregorian = 122192928000000000
		return time.Unix(0, 0).Add(time.Duration(int64(t)-gregorian) * 100), true
	}
	return time.Time{}, false
}

// RolloutFilename is the rollout summary's file name: its time, a short
// hash of the thread and the slug.
func RolloutFilename(m Stage1Output) string {
	stamp := time.Unix(m.SourceUpdatedAt, 0).UTC()
	var seed uint32
	if id, ok := uuid(m.ThreadID); ok {
		seed = binary.BigEndian.Uint32(id[12:])
		if t, ok := uuidTime(id); ok {
			stamp = t.UTC()
		}
	} else {
		for _, b := range []byte(m.ThreadID) {
			seed = seed*31 + uint32(b)
		}
	}
	const alphabet = "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ"
	value := seed % 14776336
	hash := []byte("0000")
	for i := 3; i >= 0; i-- {
		hash[i] = alphabet[value%62]
		value /= 62
	}
	var slug strings.Builder
	for _, c := range m.Slug {
		if slug.Len() >= 60 {
			break
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' {
			slug.WriteRune(c)
		} else {
			slug.WriteByte('_')
		}
	}
	prefix := stamp.Format("2006-01-02T15-04-05") + "-" + string(hash)
	if s := strings.TrimRight(slug.String(), "_"); s != "" {
		prefix += "-" + s
	}
	return prefix + ".md"
}

// CitationThreadIDs are the sources a reply cites, in the current
// rollout_ids block or the legacy thread_ids one, each once.
func CitationThreadIDs(text string) []string {
	seen := map[string]bool{}
	var ids []string
	for _, tag := range []string{"oai-mem-citation", "memory_citation"} {
		rest := text
		for {
			_, tail, ok := strings.Cut(rest, "<"+tag+">")
			if !ok {
				break
			}
			block, tail, ok := strings.Cut(tail, "</"+tag+">")
			if !ok {
				break
			}
			rest = tail
			inner, ok := xmlBlock(block, "rollout_ids")
			if !ok {
				inner, _ = xmlBlock(block, "thread_ids")
			}
			for line := range strings.SplitSeq(inner, "\n") {
				id, ok := uuid(strings.ToLower(strings.TrimSpace(line)))
				if s := hex.EncodeToString(id[:]); ok && !seen[s] {
					seen[s] = true
					ids = append(ids, canonical(id))
				}
			}
		}
	}
	return ids
}

func canonical(id [16]byte) string {
	h := hex.EncodeToString(id[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:]
}

func xmlBlock(text, tag string) (string, bool) {
	_, rest, ok := strings.Cut(text, "<"+tag+">")
	if !ok {
		return "", false
	}
	block, _, ok := strings.Cut(rest, "</"+tag+">")
	return block, ok
}
