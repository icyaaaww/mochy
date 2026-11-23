/*
 * Mochy local addition: tests of the reply annotations; see PATCH.md.
 */

package openai

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// replyTransport answers every request with body, never touching a network.
type replyTransport struct{ body, contentType string }

func (r replyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {r.contentType}},
		Body: io.NopCloser(strings.NewReader(r.body)), Request: req}, nil
}

func replyClient(t *testing.T, body, contentType string) *Client {
	t.Helper()
	c, err := NewClient(context.Background(), &Config{APIKey: "k", BaseURL: "http://upstream.invalid/v1", Model: "m",
		HTTPClient: &http.Client{Transport: replyTransport{body: body, contentType: contentType}}})
	require.NoError(t, err)
	return c
}

func completion(message string) string {
	return `{"id":"r","object":"chat.completion","choices":[{"index":0,"message":` + message +
		`,"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`
}

var citationA = Annotation{Type: "url_citation", URLCitation: &URLCitation{URL: "https://a.example/", Title: "A", Content: "cited"}}
var citationB = Annotation{Type: "url_citation", URLCitation: &URLCitation{URL: "https://b.example/", Title: "B"}}

// A reply's annotations are kept on the message, url_citation entries with
// their URL, title and cited text.
func TestGenerateKeepsAnnotations(t *testing.T) {
	c := replyClient(t, completion(`{"role":"assistant","content":"OK","annotations":[`+
		`{"type":"url_citation","url_citation":{"url":"https://a.example/","title":"A","content":"cited","start_index":0,"end_index":2}},`+
		`{"type":"url_citation","url_citation":{"url":"https://b.example/","title":"B","start_index":0,"end_index":2}}]}`), "application/json")
	msg, err := c.Generate(context.Background(), []*schema.Message{schema.UserMessage("q")})
	require.NoError(t, err)
	assert.Equal(t, "OK", msg.Content)
	assert.Equal(t, []Annotation{citationA, citationB}, GetAnnotations(msg))
}

// A reply without annotations gets no annotations entry.
func TestGenerateWithoutAnnotations(t *testing.T) {
	c := replyClient(t, completion(`{"role":"assistant","content":"OK"}`), "application/json")
	msg, err := c.Generate(context.Background(), []*schema.Message{schema.UserMessage("q")})
	require.NoError(t, err)
	assert.NotContains(t, msg.Extra, keyOfAnnotations)
}

// Annotations that are not a list of objects are left out; the reply
// stands.
func TestGenerateSkipsMalformedAnnotations(t *testing.T) {
	c := replyClient(t, completion(`{"role":"assistant","content":"OK","annotations":"cited"}`), "application/json")
	msg, err := c.Generate(context.Background(), []*schema.Message{schema.UserMessage("q")})
	require.NoError(t, err)
	assert.Equal(t, "OK", msg.Content)
	assert.NotContains(t, msg.Extra, keyOfAnnotations)
}
