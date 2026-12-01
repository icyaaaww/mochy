package protocol

import (
	"cmp"
	"encoding/json"
	"io"
	"slices"
	"strings"

	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/model/app"
)

// validJSONObject reports whether s is a single complete JSON object with no
// trailing non-whitespace tokens.
func validJSONObject(s string) bool {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) < 2 || trimmed[0] != '{' || trimmed[len(trimmed)-1] != '}' {
		return false
	}
	dec := json.NewDecoder(strings.NewReader(trimmed))
	var raw json.RawMessage
	if err := dec.Decode(&raw); err != nil {
		return false
	}
	var extra any
	return dec.Decode(&extra) == io.EOF
}

// isLengthFinish reports a provider finish reason indicating output length truncation.
func isLengthFinish(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "length", "max_tokens", "model_context_window_exceeded":
		return true
	}
	return false
}

// isFilteredFinish reports a provider finish reason indicating content filtering or refusal.
func isFilteredFinish(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "content_filter", "safety", "recitation", "refusal", "blocklist", "prohibited_content", "spii":
		return true
	}
	return false
}

func hasCorruptRune(s string) bool {
	return strings.ContainsRune(s, 0) || strings.ContainsRune(s, '\ufffd')
}

func splitOnlyFrame(sp *app.StreamSplit) *schema.Message {
	if sp == nil || sp.Keep == nil || len(sp.Keep.ToolCalls) == 0 {
		return nil
	}
	return &schema.Message{
		Role:  schema.Assistant,
		Extra: map[string]any{app.StreamSplitKey: sp},
	}
}

type chatCallState struct {
	index    int
	id       string
	typ      string
	name     string
	args     strings.Builder
	conflict bool
	badRune  bool
}

type chatSplitState struct {
	text         strings.Builder
	reasoning    strings.Builder
	filtered     bool
	fromGenerate bool
	nilIndex     bool
	nextAutoIdx  int
	calls        map[int]*chatCallState
}

func mergeAtomicField(dst *string, val string) bool {
	if val == "" {
		return true
	}
	if *dst == "" {
		*dst = val
		return true
	}
	return *dst == val
}

func (s *chatSplitState) observe(m *schema.Message, finish string) {
	if isFilteredFinish(finish) {
		s.filtered = true
	}
	if m == nil {
		return
	}
	if m.Content != "" {
		s.text.WriteString(m.Content)
	}
	if m.ReasoningContent != "" {
		s.reasoning.WriteString(m.ReasoningContent)
	}
	if len(m.ToolCalls) == 0 {
		return
	}
	if s.calls == nil {
		s.calls = map[int]*chatCallState{}
	}
	for i, tc := range m.ToolCalls {
		var idx int
		if tc.Index != nil {
			idx = *tc.Index
			if idx >= s.nextAutoIdx {
				s.nextAutoIdx = idx + 1
			}
		} else if s.fromGenerate {
			idx = i
			if idx >= s.nextAutoIdx {
				s.nextAutoIdx = idx + 1
			}
		} else {
			// Streaming tool call without Index cannot safely be merged across
			// chunks or salvaged; assign a fresh slot per call so distinct calls
			// never collapse into slot 0 and mask missing arguments.
			s.nilIndex = true
			idx = s.nextAutoIdx
			s.nextAutoIdx++
		}
		cs, ok := s.calls[idx]
		if !ok {
			cs = &chatCallState{index: idx}
			s.calls[idx] = cs
		}
		if !mergeAtomicField(&cs.id, tc.ID) ||
			!mergeAtomicField(&cs.typ, tc.Type) ||
			!mergeAtomicField(&cs.name, tc.Function.Name) {
			cs.conflict = true
		}
		if tc.Function.Arguments != "" {
			cs.args.WriteString(tc.Function.Arguments)
		}
		if hasCorruptRune(tc.ID + tc.Function.Name + tc.Function.Arguments) {
			cs.badRune = true
		}
	}
}

func (c *chatCallState) complete() bool {
	return !c.conflict && !c.badRune && c.name != "" && validJSONObject(c.args.String())
}

func (s *chatSplitState) allCallsCompleteAndContiguous() bool {
	for i := 0; i < len(s.calls); i++ {
		cs, ok := s.calls[i]
		if !ok || cs.conflict || cs.name == "" {
			return false
		}
		args := cs.args.String()
		if !validJSONObject(args) && (!strings.ContainsRune(args, 0) || !validJSONObject(strings.ReplaceAll(args, "\x00", `\u0000`))) {
			return false
		}
	}
	return true
}

func (s *chatSplitState) buildSplit(reqID string, interrupted bool, finish string) *app.StreamSplit {
	if s.filtered || s.nilIndex || len(s.calls) == 0 {
		return nil
	}
	var keepCalls, remCalls []schema.ToolCall
	cutoff := 0
	for {
		cs, ok := s.calls[cutoff]
		if !ok || !cs.complete() {
			break
		}
		idx := cs.index
		keepCalls = append(keepCalls, schema.ToolCall{
			Index:    &idx,
			ID:       cs.id,
			Type:     cs.typ,
			Function: schema.FunctionCall{Name: cs.name, Arguments: cs.args.String()},
		})
		cutoff++
	}
	if len(keepCalls) == 0 {
		return nil
	}
	var remKeys []int
	for idx := range s.calls {
		if idx >= cutoff {
			remKeys = append(remKeys, idx)
		}
	}
	slices.SortFunc(remKeys, cmp.Compare[int])
	for _, idx := range remKeys {
		cs := s.calls[idx]
		i := cs.index
		remCalls = append(remCalls, schema.ToolCall{
			Index:    &i,
			ID:       cs.id,
			Type:     cs.typ,
			Function: schema.FunctionCall{Name: cs.name, Arguments: cs.args.String()},
		})
	}
	keep := &schema.Message{
		Role:             schema.Assistant,
		Content:          s.text.String(),
		ReasoningContent: s.reasoning.String(),
		ToolCalls:        keepCalls,
	}
	// Keep only the response id (never OpenRouter's signed reasoning_details,
	// which binds to the full unmodified output).
	if reqID != "" {
		keep.Extra = map[string]any{extraRequestID: reqID}
	}
	var rem *schema.Message
	if len(remCalls) > 0 {
		rem = &schema.Message{
			Role:      schema.Assistant,
			ToolCalls: remCalls,
		}
		if !interrupted && finish != "" {
			rem.ResponseMeta = &schema.ResponseMeta{FinishReason: finish}
		}
	}
	return &app.StreamSplit{Keep: keep, Remnant: rem}
}

func chatSplitFromMessage(m *schema.Message, reqID, finish string) *app.StreamSplit {
	if m == nil || len(m.ToolCalls) == 0 {
		return nil
	}
	st := &chatSplitState{fromGenerate: true}
	st.observe(m, finish)
	return st.buildSplit(reqID, false, finish)
}

// syncGeminiCallSignatures dual-writes the legacy call-ID map from the
// positional signature list using the final committed tool call IDs so a
// rolled-back binary that only reads gemini_call_signatures still finds them.
func syncGeminiCallSignatures(v any, callIDs []string, values map[string]any) {
	list, ok := v.([][]byte)
	if !ok {
		return
	}
	seen := map[string]int{}
	for _, id := range callIDs {
		if id != "" {
			seen[id]++
		}
	}
	sigs := map[string][]byte{}
	for i, id := range callIDs {
		if i < len(list) && len(list[i]) > 0 && id != "" && seen[id] == 1 {
			sigs[id] = list[i]
		}
	}
	if len(sigs) > 0 {
		values[geminiCallSignatures] = sigs
	} else {
		delete(values, geminiCallSignatures)
	}
}

type geminiStreamCall struct {
	tc       schema.ToolCall
	sig      []byte
	complete bool
}

type geminiStreamFrame struct {
	text      string
	reasoning string
	parts     []schema.MessageOutputPart
	partSigs  [][]byte
	hasImage  bool
	topSig    []byte
	calls     []geminiStreamCall
}

type geminiSplitState struct {
	frames   []geminiStreamFrame
	filtered bool
}

func (s *geminiSplitState) observeChunk(c geminiChunk) {
	if isFilteredFinish(c.finish) {
		s.filtered = true
	}
	f := geminiStreamFrame{
		text:      c.content,
		reasoning: c.reasoning,
		parts:     slices.Clone(c.parts),
		partSigs:  slices.Clone(c.partSigs),
		topSig:    c.streamSig(),
	}
	for _, p := range c.parts {
		if p.Type == schema.ChatMessagePartTypeImageURL || p.Image != nil {
			f.hasImage = true
			break
		}
	}
	for i, tc := range c.calls {
		var sig []byte
		if i < len(c.callSigList) {
			sig = c.callSigList[i]
		}
		complete := tc.Function.Name != "" && validJSONObject(tc.Function.Arguments) &&
			!hasCorruptRune(tc.ID+tc.Function.Name+tc.Function.Arguments)
		f.calls = append(f.calls, geminiStreamCall{tc: tc, sig: sig, complete: complete})
	}
	s.frames = append(s.frames, f)
}

func (s *geminiSplitState) allCallSigs() [][]byte {
	var list [][]byte
	hasSig := false
	for _, f := range s.frames {
		for _, c := range f.calls {
			list = append(list, c.sig)
			if len(c.sig) > 0 {
				hasSig = true
			}
		}
	}
	if !hasSig {
		return nil
	}
	return list
}

func (s *geminiSplitState) buildSplit(stop string) *app.StreamSplit {
	if s.filtered || len(s.frames) == 0 {
		return nil
	}
	var keepText, keepReason strings.Builder
	var keepParts []schema.MessageOutputPart
	var keepPartSigs [][]byte
	var keepCalls []schema.ToolCall
	var keepCallSigs [][]byte
	var keepTopSig []byte
	var remText, remReason strings.Builder
	var remParts []schema.MessageOutputPart
	var remCalls []schema.ToolCall

	cut := false
	for _, f := range s.frames {
		if cut {
			remText.WriteString(f.text)
			remReason.WriteString(f.reasoning)
			remParts = append(remParts, f.parts...)
			for _, c := range f.calls {
				remCalls = append(remCalls, c.tc)
			}
			continue
		}
		badIdx := -1
		for i, c := range f.calls {
			if !c.complete {
				badIdx = i
				break
			}
		}
		if badIdx < 0 {
			keepText.WriteString(f.text)
			keepReason.WriteString(f.reasoning)
			keepParts = append(keepParts, f.parts...)
			keepPartSigs = append(keepPartSigs, f.partSigs...)
			if keepTopSig == nil && len(f.topSig) > 0 {
				keepTopSig = f.topSig
			}
			for _, c := range f.calls {
				keepCalls = append(keepCalls, c.tc)
				keepCallSigs = append(keepCallSigs, c.sig)
			}
			continue
		}
		// Frame contains an incomplete call: keep complete calls before it,
		// and conservatively place any same-frame images into Remnant because
		// intra-frame part ordering relative to the incomplete call is unknown.
		cut = true
		if f.hasImage || badIdx == 0 {
			remParts = append(remParts, f.parts...)
			remText.WriteString(f.text)
			remReason.WriteString(f.reasoning)
		} else {
			keepText.WriteString(f.text)
			keepReason.WriteString(f.reasoning)
			keepParts = append(keepParts, f.parts...)
			keepPartSigs = append(keepPartSigs, f.partSigs...)
		}
		for _, c := range f.calls[:badIdx] {
			keepCalls = append(keepCalls, c.tc)
			keepCallSigs = append(keepCallSigs, c.sig)
		}
		for _, c := range f.calls[badIdx:] {
			remCalls = append(remCalls, c.tc)
		}
	}
	if len(keepCalls) == 0 {
		return nil
	}
	keep := &schema.Message{
		Role:                     schema.Assistant,
		Content:                  keepText.String(),
		ReasoningContent:         keepReason.String(),
		AssistantGenMultiContent: keepParts,
		ToolCalls:                keepCalls,
	}
	attachGeminiKeepSigs(keep, keepCallSigs, keepPartSigs, keepTopSig)
	var rem *schema.Message
	if remText.Len() > 0 || remReason.Len() > 0 || len(remParts) > 0 || len(remCalls) > 0 {
		rem = &schema.Message{
			Role:                     schema.Assistant,
			Content:                  remText.String(),
			ReasoningContent:         remReason.String(),
			AssistantGenMultiContent: remParts,
			ToolCalls:                remCalls,
		}
		if stop != "" {
			rem.ResponseMeta = &schema.ResponseMeta{FinishReason: stop}
		}
	}
	return &app.StreamSplit{Keep: keep, Remnant: rem}
}

func attachGeminiKeepSigs(keep *schema.Message, callSigs, partSigs [][]byte, topSig []byte) {
	if slices.ContainsFunc(callSigs, func(b []byte) bool { return len(b) > 0 }) {
		if keep.Extra == nil {
			keep.Extra = map[string]any{}
		}
		keep.Extra[geminiCallSigList] = callSigs
		ids := make([]string, len(keep.ToolCalls))
		for i, tc := range keep.ToolCalls {
			ids[i] = tc.ID
		}
		syncGeminiCallSignatures(callSigs, ids, keep.Extra)
	}
	if slices.ContainsFunc(partSigs, func(b []byte) bool { return len(b) > 0 }) {
		if keep.Extra == nil {
			keep.Extra = map[string]any{}
		}
		keep.Extra[geminiPartSignatures] = partSigs
		delete(keep.Extra, geminiSignature)
	} else if len(topSig) > 0 {
		if keep.Extra == nil {
			keep.Extra = map[string]any{}
		}
		keep.Extra[geminiSignature] = topSig
	}
}

func geminiSplitFromChunk(c geminiChunk) *app.StreamSplit {
	if len(c.calls) == 0 || isFilteredFinish(c.finish) {
		return nil
	}
	var st geminiSplitState
	st.observeChunk(c)
	return st.buildSplit(c.finish)
}
