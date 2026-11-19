package domain

import "testing"

// A Files entry is a stored image "<mime>;<key>" or, when the store failed,
// the image inline as a base64 data URL; ParseFile tells them apart.
func TestParseFileStoredOrInline(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		f               string
		mime, key, data string
		ok              bool
	}{
		{"image/png;u/o1/images/a", "image/png", "u/o1/images/a", "", true},
		{InlineImage("image/png", "aGk="), "image/png", "", "aGk=", true},
		{"data:image/png;base64,", "", "", "", false},
		{"data:image/png,aGk=", "", "", "", false},
		{"no-separator", "", "", "", false},
	} {
		mime, key, data, ok := ParseFile(c.f)
		if ok != c.ok || (ok && (mime != c.mime || key != c.key || data != c.data)) {
			t.Errorf("ParseFile(%q) = %q, %q, %q, %v", c.f, mime, key, data, ok)
		}
	}
}
