package kernel

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// ErrInvalidPageCursor is a list page cursor the server did not mint.
var ErrInvalidPageCursor = errors.New("kernel: invalid page cursor")

// EncodePageCursor writes a list page's keyset position as an opaque token:
// unpadded base64url of key's JSON. Every list endpoint mints its next-page
// token here, so tokens keep one form across endpoints and server versions;
// each endpoint owns only its key's fields.
func EncodePageCursor(key any) (string, error) {
	b, err := json.Marshal(key)
	if err != nil {
		return "", fmt.Errorf("kernel: encode page cursor: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// DecodePageCursor accepts extra fields as the recording and usage APIs
// always have, including tokens issued by a newer server.
func DecodePageCursor(raw string, key any) error {
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return errors.Join(ErrInvalidPageCursor, err)
	}
	if err := json.Unmarshal(b, key); err != nil {
		return errors.Join(ErrInvalidPageCursor, err)
	}
	return nil
}

// DecodeStrictPageCursor reads a token from EncodePageCursor into key. Anything
// else is ErrInvalidPageCursor: empty, padded or another alphabet, not
// exactly one JSON value, or a field key does not have.
func DecodeStrictPageCursor(raw string, key any) error {
	if raw == "" {
		return ErrInvalidPageCursor
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return errors.Join(ErrInvalidPageCursor, err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(key); err != nil {
		return errors.Join(ErrInvalidPageCursor, err)
	}
	if err := dec.Decode(new(json.RawMessage)); !errors.Is(err, io.EOF) {
		return ErrInvalidPageCursor
	}
	return nil
}
