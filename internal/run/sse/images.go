package sse

import (
	"fmt"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// signCustom signs the images a run shows (runevent.SignImages) into
// fetchable URLs. An image_content whose image cannot be signed is dropped
// (ok false); a metadata image drops its url field.
func (e *encoder) signCustom(ev runevent.Event) (runevent.Event, bool, error) {
	out, ok, err := runevent.SignImages(ev, e.sign)
	if err != nil {
		return ev, false, fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
	}
	return out, ok, nil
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
		out = append(out, f)
	}
	entry.Files = out
	return entry
}
