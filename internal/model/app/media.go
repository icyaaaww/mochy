package app

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/cloudwego/eino/schema"

	filesapp "github.com/mochyai/mochy/internal/files/app"
	filesdomain "github.com/mochyai/mochy/internal/files/domain"
	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/msg"
)

// signedURLTTL covers one request, including a slow upstream fetch.
const signedURLTTL = 15 * time.Minute

// textImageLost replaces a tool result image that cannot be read.
const textImageLost = "\n[An image of this result could not be loaded.]"

// ImageUndeliverableReason classifies why an image could not be delivered to
// the model.
type ImageUndeliverableReason string

const (
	ImageReasonTooLarge       ImageUndeliverableReason = "too_large"
	ImageReasonPixelsTooLarge ImageUndeliverableReason = "pixels_too_large"
	ImageReasonDecodeFailed   ImageUndeliverableReason = "decode_failed"
	ImageReasonIncompressible ImageUndeliverableReason = "incompressible"
	ImageReasonNotFound       ImageUndeliverableReason = "not_found"
	ImageReasonForbidden      ImageUndeliverableReason = "forbidden"
	ImageReasonReadFailed     ImageUndeliverableReason = "read_failed"
)

// ImageUndeliverable reports an image that could not be delivered to the model.
// It carries no blob key so internal storage keys never surface in user-facing
// errors.
type ImageUndeliverable struct {
	Index  int
	Reason ImageUndeliverableReason
	Size   int64
	Limit  int64
	MaxDim int
}

func (e *ImageUndeliverable) Error() string {
	prefix := "图片"
	if e.Index > 0 {
		prefix = fmt.Sprintf("第 %d 张图片", e.Index)
	}
	switch e.Reason {
	case ImageReasonTooLarge:
		if e.Size > 0 && e.Limit > 0 {
			return fmt.Sprintf("%s无法发送给模型：大小 %s 超过上限 %s", prefix, formatImageSize(e.Size), formatImageSize(e.Limit))
		}
		if e.Limit > 0 {
			return fmt.Sprintf("%s无法发送给模型：大小超过上限 %s", prefix, formatImageSize(e.Limit))
		}
		return fmt.Sprintf("%s无法发送给模型：文件过大", prefix)
	case ImageReasonPixelsTooLarge:
		if e.MaxDim > 0 {
			return fmt.Sprintf("%s无法发送给模型：图片边长超过解码上限（%dpx）", prefix, e.MaxDim)
		}
		if e.Limit > 0 {
			return fmt.Sprintf("%s无法发送给模型：像素尺寸超过解码上限（%d 万像素）", prefix, e.Limit/10_000)
		}
		return fmt.Sprintf("%s无法发送给模型：像素尺寸超过解码上限", prefix)
	case ImageReasonDecodeFailed:
		return fmt.Sprintf("%s无法发送给模型：图片内容损坏或格式无法解码", prefix)
	case ImageReasonIncompressible:
		if e.Limit > 0 {
			return fmt.Sprintf("%s无法发送给模型：压缩后仍超过上限 %s", prefix, formatImageSize(e.Limit))
		}
		return fmt.Sprintf("%s无法发送给模型：无法压缩至限制大小内", prefix)
	case ImageReasonNotFound:
		return fmt.Sprintf("%s无法发送给模型：图片文件已缺失或被删除", prefix)
	case ImageReasonForbidden:
		return fmt.Sprintf("%s无法发送给模型：无权限读取该图片", prefix)
	default:
		return fmt.Sprintf("%s无法发送给模型：读取图片失败", prefix)
	}
}

func formatImageSize(n int64) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MiB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%.1f KiB", float64(n)/(1<<10))
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func wrapImageUndeliverable(ctx context.Context, index int, maxBytes int64, err error) error {
	if ctx.Err() != nil {
		return err
	}
	var existing *ImageUndeliverable
	if errors.As(err, &existing) {
		return existing
	}
	var tooLarge *filesdomain.ImageTooLargeError
	var pixelsErr *filesdomain.ImagePixelsError
	var out *ImageUndeliverable
	switch {
	case errors.As(err, &tooLarge):
		out = &ImageUndeliverable{Index: index, Reason: ImageReasonTooLarge, Size: tooLarge.Size, Limit: tooLarge.Limit}
	case errors.Is(err, filesdomain.ErrTooLarge):
		out = &ImageUndeliverable{Index: index, Reason: ImageReasonTooLarge, Limit: filesdomain.MaxFitSourceBytes}
	case errors.As(err, &pixelsErr):
		out = &ImageUndeliverable{Index: index, Reason: ImageReasonPixelsTooLarge, Limit: pixelsErr.Limit, MaxDim: pixelsErr.MaxDim}
	case errors.Is(err, filesdomain.ErrImagePixelsTooLarge):
		out = &ImageUndeliverable{Index: index, Reason: ImageReasonPixelsTooLarge, Limit: filesdomain.MaxDecodePixels}
	case errors.Is(err, filesdomain.ErrImageDecode), errors.Is(err, filesdomain.ErrMediaUnsupported):
		out = &ImageUndeliverable{Index: index, Reason: ImageReasonDecodeFailed}
	case errors.Is(err, filesdomain.ErrImageIncompressible):
		out = &ImageUndeliverable{Index: index, Reason: ImageReasonIncompressible, Limit: maxBytes}
	case errors.Is(err, filesdomain.ErrNotFound), errors.Is(err, ErrNotFound):
		out = &ImageUndeliverable{Index: index, Reason: ImageReasonNotFound}
	case errors.Is(err, filesdomain.ErrForbiddenKey):
		out = &ImageUndeliverable{Index: index, Reason: ImageReasonForbidden}
	default:
		out = &ImageUndeliverable{Index: index, Reason: ImageReasonReadFailed}
	}
	slog.WarnContext(ctx, "model: image undeliverable", "index", index, "reason", out.Reason, "err", err)
	return out
}

// mediaState is one call's media memory, shared by every round and
// failover attempt of a Bound: each blob is read once per call, and a channel
// that refused a link gets images inline from then on.
type mediaState struct {
	mu      sync.Mutex
	data    map[mediaCacheKey]inlined
	refused map[domain.ChannelID]bool
}

type mediaCacheKey struct {
	key       string
	file      bool
	maxBytes  int64
	pureImage bool
}

type inlined struct {
	b64        string
	mime       string
	width      int
	height     int
	origWidth  int
	origHeight int
	resized    bool
	err        error
}

func (s *mediaState) refuse(ch domain.ChannelID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.refused == nil {
		s.refused = map[domain.ChannelID]bool{}
	}
	s.refused[ch] = true
}

func (s *mediaState) refusedBy(ch domain.ChannelID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.refused[ch]
}

// readFile returns a non-image attachment's bytes as base64, reading it at most
// once per call through Images.Read.
func (c *call) readFile(ctx context.Context, key string) (inlined, error) {
	ck := mediaCacheKey{key: key, file: true}
	s := &c.media
	s.mu.Lock()
	v, ok := s.data[ck]
	s.mu.Unlock()
	if ok {
		return v, nil
	}
	data, mime, err := c.r.images.Read(ctx, c.spec.Owner, key)
	if err != nil {
		return inlined{}, err
	}
	v = inlined{b64: base64.StdEncoding.EncodeToString(data), mime: mime}
	s.mu.Lock()
	if s.data == nil {
		s.data = map[mediaCacheKey]inlined{}
	}
	s.data[ck] = v
	s.mu.Unlock()
	return v, nil
}

// readImage returns an image attachment fitted for inline delivery as base64
// along with its actual output MIME and dimensions, reading/fitting it at most
// once per call. Deterministic fit-limit errors are also remembered per call.
func (c *call) readImage(ctx context.Context, key string, maxBytes int64, pureImage bool) (inlined, error) {
	ck := mediaCacheKey{key: key, maxBytes: maxBytes, pureImage: pureImage}
	s := &c.media
	s.mu.Lock()
	v, ok := s.data[ck]
	s.mu.Unlock()
	if ok {
		return v, v.err
	}
	fitted, err := c.r.images.ReadForInline(ctx, c.spec.Owner, key, maxBytes, pureImage)
	if err != nil {
		if filesdomain.IsFitLimitError(err) {
			s.mu.Lock()
			if s.data == nil {
				s.data = map[mediaCacheKey]inlined{}
			}
			s.data[ck] = inlined{err: err}
			s.mu.Unlock()
		}
		return inlined{}, err
	}
	v = inlined{
		b64:        base64.StdEncoding.EncodeToString(fitted.Data),
		mime:       fitted.MIME,
		width:      fitted.Width,
		height:     fitted.Height,
		origWidth:  fitted.OrigWidth,
		origHeight: fitted.OrigHeight,
		resized:    fitted.Resized(),
	}
	s.mu.Lock()
	if s.data == nil {
		s.data = map[mediaCacheKey]inlined{}
	}
	s.data[ck] = v
	s.mu.Unlock()
	return v, nil
}

// inlineImageBudget returns the inline byte limit for the call's model:
// pure-image models use Caps.Image.MaxInputImageBytes (defaulting to 10 MiB);
// all other models use filesdomain.MaxInlineFitBytes (3.5 MiB).
func (c *call) inlineImageBudget() int64 {
	if c.caps.IsPureImage() {
		if c.caps.Image != nil && c.caps.Image.MaxInputImageBytes > 0 {
			return int64(c.caps.Image.MaxInputImageBytes)
		}
		return filesdomain.MaxInlineBytes
	}
	return filesdomain.MaxInlineFitBytes
}

// prepare shapes input for cand and resolves its media parts: tool result
// images always inline (via ReadForInline); user and assistant images inline
// when required (no public URL, URL-less format, multipart pure-image, or
// channel previously refused links) or preferred (cand.InlineImages), and sign
// URLs otherwise. Bare base64 images without blob keys are also validated and
// fitted in-place. An undeliverable user or assistant image fails immediately
// with *ImageUndeliverable so incomplete image turns are never sent upstream.
// Changed messages are copies; input is never mutated.
func (c *call) prepare(ctx context.Context, cand domain.Candidate, input []*schema.Message) (
	out []*schema.Message, linked bool, err error) {
	canLink := c.r.linksImages(cand)
	pureImage := c.caps.IsPureImage()
	multipartPure := pureImage && domain.TraitsOf(cand.Format).PureImageInlineRef
	mustInline := !canLink || multipartPure || c.media.refusedBy(cand.Channel)
	inline := mustInline || cand.InlineImages
	maxBytes := c.inlineImageBudget()
	out = shapeForModel(input)
	lastUserIdx := -1
	for i := len(out) - 1; i >= 0; i-- {
		if out[i].Role == schema.User && !msg.IsInputNotice(out[i]) {
			lastUserIdx = i
			break
		}
	}
	suppressNotes := pureImage || c.spec.SuppressImageNotes
	pullHint := ""
	if !suppressNotes && c.caps.ToolsSupported() {
		pullHint = c.spec.AttachmentPullHint
	}
	copied := false
	for i, m := range out {
		notice := msg.IsInputNotice(m)
		if !needsMedia(m) {
			if notice {
				if !copied {
					out, copied = slices.Clone(out), true
				}
				out[i] = msg.ClearInputNotice(m)
			}
			continue
		}
		if !copied {
			out, copied = slices.Clone(out), true
		}
		if notice {
			m = msg.ClearInputNotice(m)
		}
		if m.Role == schema.Tool {
			out[i] = c.toolShape(ctx, m, maxBytes)
			continue
		}
		u := &userMedia{
			c:             c,
			mustInline:    mustInline,
			inline:        inline,
			maxBytes:      maxBytes,
			pureImage:     pureImage,
			suppressNotes: suppressNotes,
			pullHint:      pullHint,
			historical:    i < lastUserIdx,
		}
		if out[i], err = rewrite(ctx, m, u); err != nil {
			return nil, false, err
		}
		linked = linked || u.linked
	}
	return out, linked, nil
}

// linksImages reports whether cand can send a user's stored image as a
// signed link: the deployment's URLs are public and the format takes image
// URLs.
func (r *Router) linksImages(cand domain.Candidate) bool {
	return !domain.InlineImage(r.publicURL, domain.TraitsOf(cand.Format).ImageURL)
}

type userMedia struct {
	c             *call
	mustInline    bool
	inline        bool
	maxBytes      int64
	pureImage     bool
	suppressNotes bool
	pullHint      string
	historical    bool
	linked        bool
}

func isDefinitiveLocalImageErr(err error) bool {
	return errors.Is(err, filesdomain.ErrNotFound) ||
		errors.Is(err, ErrNotFound) ||
		errors.Is(err, filesdomain.ErrForbiddenKey) ||
		errors.Is(err, filesdomain.ErrImageDecode)
}

func fitLimitReason(err error) string {
	var tooLarge *filesdomain.ImageTooLargeError
	var pixErr *filesdomain.ImagePixelsError
	switch {
	case errors.As(err, &tooLarge):
		if tooLarge.Limit > 0 {
			return fmt.Sprintf("exceeds %s inline image limit", formatImageSize(tooLarge.Limit))
		}
		return "exceeds inline image size limit"
	case errors.Is(err, filesdomain.ErrTooLarge):
		return fmt.Sprintf("exceeds %s inline image limit", formatImageSize(filesdomain.MaxFitSourceBytes))
	case errors.As(err, &pixErr):
		if pixErr.MaxDim > 0 {
			return fmt.Sprintf("dimensions %dx%d exceed %dpx inline limit", pixErr.Width, pixErr.Height, pixErr.MaxDim)
		}
		return fmt.Sprintf("dimensions %dx%d exceed inline pixel limit", pixErr.Width, pixErr.Height)
	case errors.Is(err, filesdomain.ErrImagePixelsTooLarge):
		return "exceeds inline pixel limit"
	case errors.Is(err, filesdomain.ErrImageIncompressible):
		return "could not be compressed within inline byte limit"
	default:
		return "cannot be sent inline"
	}
}

func resizedImageNote(v inlined, pullHint string) string {
	if !v.resized {
		return ""
	}
	if pullHint != "" {
		return fmt.Sprintf("[image resized for delivery: original %dx%d -> %dx%d; %s]",
			v.origWidth, v.origHeight, v.width, v.height, pullHint)
	}
	return fmt.Sprintf("[image resized for delivery: original %dx%d -> %dx%d]",
		v.origWidth, v.origHeight, v.width, v.height)
}

// resolveImage resolves one stored image part (key) into inline fitted bytes or
// a signed URL. When allowUserNotes is true (non-pure-image user input), it
// also returns an optional resize note or degrades fit-limit failures into an
// explanatory omission note when pullHint is set (or for historical over-pixel
// images) so large images do not interrupt or lock a branch.
func (u *userMedia) resolveImage(ctx context.Context, p *schema.MessagePartCommon, key string, index int, allowUserNotes bool) (note string, omitted bool, err error) {
	handleFitErr := func(rerr error) (string, bool, error) {
		if allowUserNotes && !u.pureImage && filesdomain.IsFitLimitError(rerr) {
			if u.pullHint != "" {
				return fmt.Sprintf("[image omitted: %s; %s]", fitLimitReason(rerr), u.pullHint), true, nil
			}
			if u.historical && errors.Is(rerr, filesdomain.ErrImagePixelsTooLarge) {
				return fmt.Sprintf("[image omitted: %s]", fitLimitReason(rerr)), true, nil
			}
		}
		return "", false, wrapImageUndeliverable(ctx, index, u.maxBytes, rerr)
	}
	var rerr error
	if u.inline {
		var v inlined
		if v, rerr = u.inlineImagePart(ctx, p, key); rerr == nil {
			if allowUserNotes && !u.suppressNotes {
				return resizedImageNote(v, u.pullHint), false, nil
			}
			return "", false, nil
		}
		if u.mustInline || isDefinitiveLocalImageErr(rerr) || (u.pullHint != "" && errors.Is(rerr, filesdomain.ErrImagePixelsTooLarge)) {
			return handleFitErr(rerr)
		}
		// Channel merely preferred InlineImages on a link-capable route and
		// inline delivery hit a size/fit limit or transient read error: fall
		// back to signing a URL before giving up.
		url, serr := u.c.r.images.SignedURL(ctx, u.c.spec.Owner, key, signedURLTTL)
		if serr == nil {
			p.URL, u.linked = &url, true
			return "", false, nil
		}
		return handleFitErr(rerr)
	}
	url, err := u.c.r.images.SignedURL(ctx, u.c.spec.Owner, key, signedURLTTL)
	if err == nil {
		p.URL, u.linked = &url, true
		return "", false, nil
	}
	var v inlined
	if v, rerr = u.inlineImagePart(ctx, p, key); rerr != nil {
		return handleFitErr(rerr)
	}
	if allowUserNotes && !u.suppressNotes {
		return resizedImageNote(v, u.pullHint), false, nil
	}
	return "", false, nil
}

// fitBareBase64 validates and fits a bare base64 image without allocating past
// MaxFitSourceBytes and canonicalizes non-standard (URL-safe/unpadded/data-URI)
// encodings into standard padded base64 for downstream protocol encoders.
func fitBareBase64(ctx context.Context, rawIn string, maxBytes int64, pureImage bool, index int) (inlined, error) {
	rawB64 := strings.TrimSpace(rawIn)
	hasPrefix := false
	if strings.HasPrefix(rawB64, "data:") {
		_, data, ok := strings.Cut(rawB64, ",")
		if !ok {
			return inlined{}, &ImageUndeliverable{Index: index, Reason: ImageReasonDecodeFailed}
		}
		rawB64 = data
		hasPrefix = true
	}
	if rawB64 == "" {
		return inlined{}, &ImageUndeliverable{Index: index, Reason: ImageReasonDecodeFailed}
	}
	// Bound decoded size before allocating the decoded byte slice.
	est := base64UpperBound(rawB64)
	if est > filesdomain.MaxFitSourceBytes {
		return inlined{}, &ImageUndeliverable{Index: index, Reason: ImageReasonTooLarge, Size: est, Limit: filesdomain.MaxFitSourceBytes}
	}
	raw, err := kernel.DecodeBase64(rawB64)
	if err != nil || len(raw) == 0 {
		return inlined{}, &ImageUndeliverable{Index: index, Reason: ImageReasonDecodeFailed}
	}
	if int64(len(raw)) > filesdomain.MaxFitSourceBytes {
		return inlined{}, &ImageUndeliverable{Index: index, Reason: ImageReasonTooLarge, Size: int64(len(raw)), Limit: filesdomain.MaxFitSourceBytes}
	}
	limits := filesapp.InlineFitLimits(maxBytes)
	if pureImage {
		limits = filesapp.PureImageFitLimits(maxBytes)
	}
	fitted, err := filesapp.FitImage(ctx, raw, limits)
	if err != nil {
		return inlined{}, wrapImageUndeliverable(ctx, index, maxBytes, err)
	}
	b64 := rawB64
	if !fitted.Passthrough || hasPrefix || !isStdBase64(rawB64) {
		b64 = base64.StdEncoding.EncodeToString(fitted.Data)
	}
	return inlined{
		b64:        b64,
		mime:       fitted.MIME,
		width:      fitted.Width,
		height:     fitted.Height,
		origWidth:  fitted.OrigWidth,
		origHeight: fitted.OrigHeight,
		resized:    fitted.Resized(),
	}, nil
}

func base64UpperBound(s string) int64 {
	n := int64(len(s))
	if n == 0 {
		return 0
	}
	pad := int64(0)
	if s[len(s)-1] == '=' {
		pad++
		if len(s) >= 2 && s[len(s)-2] == '=' {
			pad++
		}
	}
	return (n*3)/4 - pad
}

func isStdBase64(s string) bool {
	return len(s)%4 == 0 && !strings.ContainsAny(s, "-_\r\n \t")
}

// resolveBareBase64 validates and fits an inline base64 image that has no blob
// key so it cannot bypass fitting or pixel/format validation. Because bare
// base64 images have no attachment URI, any resize note omits pullHint.
func (u *userMedia) resolveBareBase64(ctx context.Context, p *schema.MessagePartCommon, index int, allowUserNotes bool) (string, error) {
	rawIn := ""
	if p.Base64Data != nil {
		rawIn = *p.Base64Data
	}
	v, err := fitBareBase64(ctx, rawIn, u.maxBytes, u.pureImage, index)
	if err != nil {
		return "", err
	}
	b64 := v.b64
	p.Base64Data = &b64
	p.URL = nil
	p.MIMEType = v.mime
	if allowUserNotes && !u.suppressNotes {
		return resizedImageNote(v, ""), nil
	}
	return "", nil
}

// resolveFile preserves the existing non-image file attachment contract using
// Images.Read so non-image files never enter image decoding.
func (u *userMedia) resolveFile(ctx context.Context, p *schema.MessagePartCommon, key string) {
	if err := u.placeFile(ctx, p, key); err != nil {
		slog.WarnContext(ctx, "model: file left unresolved", "key", key, "err", err)
		p.URL = nil
	}
}

func (u *userMedia) placeFile(ctx context.Context, p *schema.MessagePartCommon, key string) error {
	var rerr error
	if u.inline {
		if rerr = u.inlineFilePart(ctx, p, key); rerr == nil || u.mustInline {
			return rerr
		}
	}
	url, err := u.c.r.images.SignedURL(ctx, u.c.spec.Owner, key, signedURLTTL)
	switch {
	case err == nil:
		p.URL, u.linked = &url, true
		return nil
	case rerr != nil:
		return errors.Join(rerr, err)
	}
	if rerr = u.inlineFilePart(ctx, p, key); rerr != nil {
		return errors.Join(err, rerr)
	}
	return nil
}

func (u *userMedia) inlineImagePart(ctx context.Context, p *schema.MessagePartCommon, key string) (inlined, error) {
	v, err := u.c.readImage(ctx, key, u.maxBytes, u.pureImage)
	if err == nil {
		b64 := v.b64
		p.URL, p.Base64Data, p.MIMEType = nil, &b64, v.mime
	}
	return v, err
}

func (u *userMedia) inlineFilePart(ctx context.Context, p *schema.MessagePartCommon, key string) error {
	v, err := u.c.readFile(ctx, key)
	if err == nil {
		mime := p.MIMEType
		if mime == "" {
			mime = v.mime
		}
		p.URL, p.Base64Data, p.MIMEType = nil, &v.b64, mime
	}
	return err
}

// toolShape is how a model receives a tool result with images: no Content, its
// text then its images, each base64 (using ReadForInline's actual MIME) and
// nothing else, so every round sends the same bytes. An image that cannot be
// read is said in the text instead.
func (c *call) toolShape(ctx context.Context, m *schema.Message, maxBytes int64) *schema.Message {
	var text strings.Builder
	text.WriteString(m.Content)
	var images []schema.MessageInputPart
	for _, p := range m.UserInputMultiContent {
		switch {
		case p.Type == schema.ChatMessagePartTypeText:
			text.WriteString(p.Text)
		case p.Image == nil:
			continue
		default:
			key, ok := msg.InputBlobKey(p)
			if !ok {
				if p.Image.Base64Data != nil {
					v, err := fitBareBase64(ctx, *p.Image.Base64Data, maxBytes, false, len(images)+1)
					if err != nil {
						text.WriteString(textImageLost)
						continue
					}
					b64 := v.b64
					images = append(images, schema.MessageInputPart{Type: schema.ChatMessagePartTypeImageURL,
						Image: &schema.MessageInputImage{MessagePartCommon: schema.MessagePartCommon{
							Base64Data: &b64, MIMEType: v.mime}}})
					continue
				}
				images = append(images, p)
				continue
			}
			v, err := c.readImage(ctx, key, maxBytes, false)
			if err != nil {
				text.WriteString(textImageLost)
				continue
			}
			images = append(images, schema.MessageInputPart{Type: schema.ChatMessagePartTypeImageURL,
				Image: &schema.MessageInputImage{MessagePartCommon: schema.MessagePartCommon{
					Base64Data: &v.b64, MIMEType: v.mime}}})
		}
	}
	s := *m
	s.Content = ""
	s.UserInputMultiContent = append([]schema.MessageInputPart{
		{Type: schema.ChatMessagePartTypeText, Text: text.String()}}, images...)
	return &s
}

func hasBlob(m *schema.Message) bool {
	for _, p := range m.UserInputMultiContent {
		if _, ok := msg.InputBlobKey(p); ok {
			return true
		}
	}
	for _, p := range m.AssistantGenMultiContent {
		if _, ok := msg.OutputBlobKey(p); ok {
			return true
		}
	}
	return false
}

func needsMedia(m *schema.Message) bool {
	if hasBlob(m) {
		return true
	}
	for _, p := range m.UserInputMultiContent {
		if p.Image != nil && p.Image.Base64Data != nil {
			return true
		}
	}
	for _, p := range m.AssistantGenMultiContent {
		if p.Image != nil && p.Image.Base64Data != nil {
			return true
		}
	}
	return false
}

// rewrite copies m deep enough that u may resolve its media parts, clearing
// internal blob keys on both input and output parts before resolving so they
// can never leak to an upstream model. For user input messages, a fresh parts
// slice is built so downscale notes or pullable omissions preserve part order
// without mutating m across retries.
func rewrite(ctx context.Context, m *schema.Message, u *userMedia) (*schema.Message, error) {
	c := *m
	if len(m.UserInputMultiContent) > 0 {
		allowUserNotes := m.Role == schema.User
		parts := make([]schema.MessageInputPart, 0, len(m.UserInputMultiContent))
		imgIdx := 0
		for _, orig := range m.UserInputMultiContent {
			p := orig
			if p.Image != nil {
				imgIdx++
			}
			key, hasKey := msg.InputBlobKey(p)
			if hasKey {
				msg.ClearInputBlobKey(&p)
				if p.Image != nil {
					img := *p.Image
					note, omitted, err := u.resolveImage(ctx, &img.MessagePartCommon, key, imgIdx, allowUserNotes)
					if err != nil {
						return nil, err
					}
					if omitted {
						parts = append(parts, schema.MessageInputPart{Type: schema.ChatMessagePartTypeText, Text: note})
						continue
					}
					p.Image = &img
					parts = append(parts, p)
					if note != "" {
						parts = append(parts, schema.MessageInputPart{Type: schema.ChatMessagePartTypeText, Text: note})
					}
					continue
				}
				if p.File != nil {
					file := *p.File
					u.resolveFile(ctx, &file.MessagePartCommon, key)
					p.File = &file
				}
				parts = append(parts, p)
				continue
			}
			if p.Image != nil && p.Image.Base64Data != nil {
				img := *p.Image
				note, err := u.resolveBareBase64(ctx, &img.MessagePartCommon, imgIdx, allowUserNotes)
				if err != nil {
					return nil, err
				}
				p.Image = &img
				parts = append(parts, p)
				if note != "" {
					parts = append(parts, schema.MessageInputPart{Type: schema.ChatMessagePartTypeText, Text: note})
				}
				continue
			}
			parts = append(parts, p)
		}
		c.UserInputMultiContent = parts
	}
	if len(m.AssistantGenMultiContent) > 0 {
		c.AssistantGenMultiContent = slices.Clone(m.AssistantGenMultiContent)
		imgIdx := 0
		for i := range c.AssistantGenMultiContent {
			p := &c.AssistantGenMultiContent[i]
			if p.Image != nil {
				imgIdx++
			}
			key, hasKey := msg.OutputBlobKey(*p)
			if hasKey {
				msg.ClearOutputBlobKey(p)
				if p.Image != nil {
					img := *p.Image
					if _, _, err := u.resolveImage(ctx, &img.MessagePartCommon, key, imgIdx, false); err != nil {
						return nil, err
					}
					p.Image = &img
				}
				continue
			}
			if p.Image != nil && p.Image.Base64Data != nil {
				img := *p.Image
				if _, err := u.resolveBareBase64(ctx, &img.MessagePartCommon, imgIdx, false); err != nil {
					return nil, err
				}
				p.Image = &img
			}
		}
	}
	return &c, nil
}
