/*
 * Mochy local addition: tests of Config.WebSearch and the web search
 * result blocks; see PATCH.md.
 */

package claude

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/cloudwego/eino/schema"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A client with WebSearch sends the web_search server tool on every request
// without forcing tool_choice.
func TestWebSearchRequestAttachesServerTool(t *testing.T) {
	cm := &ChatModel{model: "claude-test", maxTokens: 100, webSearch: &WebSearch{
		MaxUses: 3, AllowedDomains: []string{"example.com"}}}
	params, _, err := cm.genParamsAndOptions([]*schema.Message{schema.UserMessage("q")})
	require.NoError(t, err)
	raw, err := json.Marshal(params)
	require.NoError(t, err)
	var body struct {
		Tools      []json.RawMessage `json:"tools"`
		ToolChoice json.RawMessage   `json:"tool_choice"`
	}
	require.NoError(t, json.Unmarshal(raw, &body))
	require.Len(t, body.Tools, 1)
	assert.JSONEq(t, `{"type":"web_search_20250305","name":"web_search","max_uses":3,"allowed_domains":["example.com"]}`, string(body.Tools[0]))
	assert.Empty(t, body.ToolChoice)
}

// A client without WebSearch sends neither the tool nor a tool choice.
func TestNoWebSearchSendsNoServerTool(t *testing.T) {
	cm := &ChatModel{model: "claude-test", maxTokens: 100}
	params, _, err := cm.genParamsAndOptions([]*schema.Message{schema.UserMessage("q")})
	require.NoError(t, err)
	raw, err := json.Marshal(params)
	require.NoError(t, err)
	assert.NotContains(t, string(raw), "web_search")
	assert.NotContains(t, string(raw), "tool_choice")
}

const webSearchBlocks = `[
	{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{"query":"q"}},
	{"type":"web_search_tool_result","tool_use_id":"srv_1","content":[
		{"type":"web_search_result","title":"A","url":"https://a.example/1","encrypted_content":"enc","page_age":null},
		{"type":"web_search_result","title":"B","url":"https://b.example/2","encrypted_content":"enc","page_age":"1 day"}]},
	{"type":"server_tool_use","id":"srv_2","name":"web_search","input":{"query":"q2"}},
	{"type":"web_search_tool_result","tool_use_id":"srv_2","content":{"type":"web_search_tool_result_error","error_code":"max_uses_exceeded"}},
	{"type":"text","text":"OK"}]`

var wantWebSearchResults = []WebSearchResult{
	{ToolUseID: "srv_1", Results: []WebSearchResultItem{{Title: "A", URL: "https://a.example/1"}, {Title: "B", URL: "https://b.example/2"}}},
	{ToolUseID: "srv_2", ErrorCode: "max_uses_exceeded"},
}

// A reply's web search blocks become its WebSearchResults, a failed search
// with its error code; the server_tool_use blocks are no tool calls.
func TestWebSearchResultBlocks(t *testing.T) {
	var resp anthropic.Message
	require.NoError(t, json.Unmarshal([]byte(`{"id":"msg","type":"message","role":"assistant","model":"claude-test",`+
		`"content":`+webSearchBlocks+`,"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`), &resp))
	msg, err := convOutputMessage(&resp)
	require.NoError(t, err)
	assert.Equal(t, "OK", msg.Content)
	assert.Empty(t, msg.ToolCalls)
	assert.Equal(t, wantWebSearchResults, GetWebSearchResults(msg))
}

// Streamed, a server_tool_use block's input deltas make no tool call, and
// the result blocks, one per chunk, join into the reply's results in order.
func TestWebSearchResultStream(t *testing.T) {
	var blocks []json.RawMessage
	require.NoError(t, json.Unmarshal([]byte(webSearchBlocks), &blocks))
	events := []string{`{"type":"message_start","message":{"id":"msg","type":"message","role":"assistant","model":"claude-test",` +
		`"content":[],"usage":{"input_tokens":1,"output_tokens":0}}}`}
	for i, b := range blocks {
		start := string(b)
		var head struct{ Type string }
		require.NoError(t, json.Unmarshal(b, &head))
		if head.Type == "server_tool_use" {
			start = `{"type":"server_tool_use","id":"srv_` + strconv.Itoa(i/2+1) + `","name":"web_search","input":{}}`
		}
		events = append(events, `{"type":"content_block_start","index":`+strconv.Itoa(i)+`,"content_block":`+start+`}`)
		if head.Type == "server_tool_use" {
			events = append(events, `{"type":"content_block_delta","index":`+strconv.Itoa(i)+
				`,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"q\"}"}}`)
		}
		events = append(events, `{"type":"content_block_stop","index":`+strconv.Itoa(i)+`}`)
	}
	events = append(events, `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":1}}`,
		`{"type":"message_stop"}`)
	sc := &streamContext{}
	var chunks []*schema.Message
	for _, e := range events {
		var ev anthropic.MessageStreamEventUnion
		require.NoError(t, json.Unmarshal([]byte(e), &ev))
		msg, err := convStreamEvent(ev, sc)
		require.NoError(t, err)
		if msg != nil {
			chunks = append(chunks, msg)
		}
	}
	msg, err := schema.ConcatMessages(chunks)
	require.NoError(t, err)
	assert.Equal(t, "OK", msg.Content)
	assert.Empty(t, msg.ToolCalls)
	assert.Equal(t, wantWebSearchResults, GetWebSearchResults(msg))
}
