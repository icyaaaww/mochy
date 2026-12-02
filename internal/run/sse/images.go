package sse

import (
	"fmt"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/runevent"
)

// signCustom writes the images a run shows as clients see them
// (runevent.SignImages). An image whose key does not sign keeps its
// identity without a url, an image_content's as a metadata image's.
func (e *encoder) signCustom(ev runevent.Event) (runevent.Event, error) {
	out, _, err := runevent.SignImages(ev, e.sign)
	if err != nil {
		return ev, fmt.Errorf("%w: %s: %w", errUndecodable, ev.Name, err)
	}
	return out, nil
}

// signInboxEntry is entry as a client reads it: each stored image in
// Files signed into a fetchable URL, inline data URLs kept, and Quoted
// written out as QuotedRefs at the same places. A key that does not sign
// keeps its stored "<mime>;<key>" form, the image's identity without a
// URL, so every image stays at its place, as a silent replay sends them.
func (e *encoder) signInboxEntry(entry runevent.InboxEntry) runevent.InboxEntry {
	sign := e.sign
	if e.silent {
		sign = nil
	}
	if len(entry.Files) > 0 {
		files := make([]string, len(entry.Files))
		for i, f := range entry.Files {
			files[i] = signInboxFile(f, sign)
		}
		entry.Files = files
	}
	if len(entry.Quoted) > 0 {
		quoted := inboxdomain.Quotes(entry.Quoted)
		entry.QuotedRefs = make([]string, len(entry.Files))
		for i := range entry.QuotedRefs {
			entry.QuotedRefs[i] = quoted.At(i).Format()
		}
	}
	entry.Quoted = nil
	return entry
}

// signInboxFile is Files entry f as a client reads it: a stored image's
// URL when sign signs its key, else f as it is.
func signInboxFile(f string, sign func(string) (string, error)) string {
	_, key, data, ok := inboxdomain.ParseFile(f)
	if sign == nil || !ok || data != "" || key == "" {
		return f
	}
	if u, err := sign(key); err == nil && u != "" {
		return u
	}
	return f
}
