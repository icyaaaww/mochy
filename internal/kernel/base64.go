package kernel

import "encoding/base64"

// base64Variants are the encodings tried in order when decoding flexible
// base64 inputs.
var base64Variants = []*base64.Encoding{
	base64.StdEncoding,
	base64.RawStdEncoding,
	base64.URLEncoding,
	base64.RawURLEncoding,
}

// DecodeBase64 decodes data under the first of the four standard or URL
// (padded or unpadded) base64 encodings that accepts it.
func DecodeBase64(data string) ([]byte, error) {
	var err error
	for _, enc := range base64Variants {
		var b []byte
		if b, err = enc.DecodeString(data); err == nil {
			return b, nil
		}
	}
	return nil, err
}

// Base64DecodedLen bounds the decoded length before allocating a buffer.
// It is exact for padded and raw base64 without embedded line breaks.
func Base64DecodedLen(s string) int64 {
	n := int64(len(s)) * 3 / 4
	if len(s) > 0 && s[len(s)-1] == '=' {
		n--
		if len(s) > 1 && s[len(s)-2] == '=' {
			n--
		}
	}
	return max(0, n)
}
