package sse

import (
	"fmt"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/runevent"
)

// signCustom signs the images a run shows (runevent.EditImages) into
// fetchable URLs. An image_content whose image cannot be signed is dropped
// (ok false); a metadata image drops its url field.
func (e *encoder) signCustom(ev runevent.Event) (runevent.Event, bool, error) {
	if e.sign == nil {
		return ev, true, nil
	}
	lost := false
	out, _, err := runevent.EditImages(ev, func(img map[string]any) bool {
		if !e.signURL(img) {
			return false
		}
		lost = lost || img["url"] == nil
		return true
	})
	if err != nil {
		return ev, false, fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
	}
	if lost && ev.Name == runevent.ImageContentName {
		return ev, false, nil
	}
	return out, true, nil
}

func (e *encoder) signURL(m map[string]any) bool {
	u, _ := m["url"].(string)
	key, ok := msg.BlobKey(u)
	if !ok {
		return false
	}
	if s, err := e.sign(key); err == nil {
		m["url"] = s
	} else {
		delete(m, "url")
	}
	return true
}

// signInboxEntry signs any stored image references in entry.Files into
// fetchable URLs while keeping inline data URLs intact.
func (e *encoder) signInboxEntry(entry runevent.InboxEntry) runevent.InboxEntry {
	if e.silent || e.sign == nil || len(entry.Files) == 0 {
		return entry
	}
	out := make([]string, 0, len(entry.Files))
	for _, f := range entry.Files {
		if _, key, data, ok := inboxdomain.ParseFile(f); ok {
			if data != "" {
				out = append(out, f)
				continue
			}
			if key != "" {
				if u, err := e.sign(key); err == nil && u != "" {
					out = append(out, u)
				}
				continue
			}
		}
		if key, ok := msg.BlobKey(f); ok {
			if u, err := e.sign(key); err == nil && u != "" {
				out = append(out, u)
			}
			continue
		}
		out = append(out, f)
	}
	entry.Files = out
	return entry
}
