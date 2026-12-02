package kernel

// ImageParams are the vendor-agnostic per-request image generation controls.
// Every field is optional; zero values mean "auto" (omit on the wire).
// All fields are comparable so value structs embedding ImageParams remain comparable.
type ImageParams struct {
	AspectRatio string `json:"aspect_ratio,omitempty"`
	Resolution  string `json:"resolution,omitempty"`
	Quality     string `json:"quality,omitempty"`
	Background  string `json:"background,omitempty"`
	N           int    `json:"n,omitempty"`
}

// IsZero reports whether every control is unset ("auto").
func (p ImageParams) IsZero() bool { return p == (ImageParams{}) }
