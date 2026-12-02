package app

import (
	"fmt"

	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	"github.com/mochyai/mochy/internal/msg"
	"github.com/mochyai/mochy/internal/run/domain"
)

// content of m as the inbox stores it: Text is m's Content, or else its
// text parts joined (domain.JoinText); Files holds each stored image as
// imageFile and each inline one (its store failed) as
// inboxdomain.InlineImage. Any other part is rejected.
func content(m *msg.Message) (inboxdomain.Content, error) {
	texts := make([]string, 0, len(m.UserInputMultiContent))
	var files []string
	for _, p := range m.UserInputMultiContent {
		switch {
		case p.Type == "text": // eino ChatMessagePartTypeText; run/app links no eino
			if p.Text != "" {
				texts = append(texts, p.Text)
			}
		case p.Type == "image_url" && p.Image != nil && p.Image.Base64Data != nil && p.Image.URL == nil:
			bare, ok := domain.ImageMIME(p.Image.MIMEType)
			if !ok {
				return inboxdomain.Content{}, fmt.Errorf("run: %w: %w: %s", ErrUnsupportedContent, domain.ErrImageMIME, p.Image.MIMEType)
			}
			files = append(files, inboxdomain.InlineImage(bare, *p.Image.Base64Data))
		case p.Type == "image_url" && p.Image != nil && p.Image.Base64Data == nil && p.Image.URL == nil:
			key, ok := msg.InputBlobKey(p)
			if !ok {
				return inboxdomain.Content{}, fmt.Errorf("run: %w: image without data or key", ErrUnsupportedContent)
			}
			f, err := imageFile(p.Image.MIMEType, key)
			if err != nil {
				return inboxdomain.Content{}, err
			}
			files = append(files, f)
		default:
			return inboxdomain.Content{}, fmt.Errorf("run: %w: %q", ErrUnsupportedContent, p.Type)
		}
	}
	c := inboxdomain.Content{Text: m.Content, Files: files}
	if c.Text == "" {
		c.Text = domain.JoinText(texts)
	}
	return c, nil
}

// imageFile is a stored image as an inbox file entry: "<mime>;<key>",
// the bare type, which holds no ';'.
func imageFile(mime, key string) (string, error) {
	bare, ok := domain.ImageMIME(mime)
	if !ok {
		return "", fmt.Errorf("run: %w: %w: %s", ErrUnsupportedContent, domain.ErrImageMIME, mime)
	}
	return bare + ";" + key, nil
}
