package domain

// Event kinds: the only vocabulary of a recording. A kind is the cross-end
// contract of the bundle (the browser uploads client kinds, the admin view
// reads both), so every set of kinds the code treats alike (upload
// allowlist, consent markers, ...) is a property in kinds below, never a
// list kept at its use.
//
// The frontend mirrors this table word for word in its experience types
// (ClientKind / ServerKind). Adding, renaming or removing a kind changes
// both.
const (
	// Client (browser) kinds.
	KindClientSnapshot  = "client_snapshot"
	KindUIAction        = "ui_action"
	KindStreamOpen      = "stream_open"
	KindStreamResponse  = "stream_response"
	KindStreamChunk     = "stream_chunk"
	KindStreamEnd       = "stream_end"
	KindStreamIdentity  = "stream_identity"
	KindAPIRequest      = "api_request"
	KindAPIResponse     = "api_response"
	KindRecordingPaused = "recording_paused"

	// Recorded by both ends.
	KindRecordingError = "recording_error"

	// Server kinds.
	KindProviderConfig     = "provider_config"
	KindLLMRequest         = "llm_request"
	KindLLMRequestBody     = "llm_request_body"
	KindLLMRequestBodyEnd  = "llm_request_body_end"
	KindLLMResponse        = "llm_response"
	KindLLMResponseBody    = "llm_response_body"
	KindLLMResponseBodyEnd = "llm_response_body_end"
	KindLLMError           = "llm_error"
)

// KindSpec is what the code does with a kind. The zero value is an
// unregistered kind: nobody may upload it.
type KindSpec struct {
	// Client: a browser records it, so an upload may carry it. Server: the
	// backend records it. A kind has at least one of the two.
	Client, Server bool
	// Marker carries no conversation content (a pause or loss notice), so a
	// client one stamped after consent ended is still kept, as long as the
	// user had opted in before. It marks the recording incomplete, not failed.
	Marker bool
	// Error marks the recording as having an error.
	Error bool
	// SessionRead is half of an API exchange, which a turn may carry only when
	// it is a GET /api/v1/sessions/{id} of the turn's own session: the history
	// read that settles the turn once its stream ends.
	SessionRead bool
}

var kinds = map[string]KindSpec{
	KindClientSnapshot:  {Client: true},
	KindUIAction:        {Client: true},
	KindStreamOpen:      {Client: true},
	KindStreamResponse:  {Client: true},
	KindStreamChunk:     {Client: true},
	KindStreamEnd:       {Client: true},
	KindStreamIdentity:  {Client: true},
	KindAPIRequest:      {Client: true, SessionRead: true},
	KindAPIResponse:     {Client: true, SessionRead: true},
	KindRecordingPaused: {Client: true, Marker: true},

	KindRecordingError: {Client: true, Server: true, Marker: true},

	KindProviderConfig:     {Server: true},
	KindLLMRequest:         {Server: true},
	KindLLMRequestBody:     {Server: true},
	KindLLMRequestBodyEnd:  {Server: true},
	KindLLMResponse:        {Server: true},
	KindLLMResponseBody:    {Server: true},
	KindLLMResponseBodyEnd: {Server: true},
	KindLLMError:           {Server: true, Error: true},
}

// KindOf is the spec of kind; the zero KindSpec when it is not registered.
func KindOf(kind string) KindSpec { return kinds[kind] }
