package otlp

import (
	"bytes"
	"encoding/json"
	"strconv"
	"time"

	"github.com/mochyai/mochy/internal/obs"
)

func (e *Exporter) buildPayload(batch []obs.SpanData) exportTraceRequest {
	spans := make([]otlpSpan, 0, len(batch))
	for _, sp := range batch {
		st := spanStatus{Code: 1}
		if sp.Err {
			st = spanStatus{Code: 2, Message: sp.ErrMsg}
		}
		var attrs []keyValue
		if len(sp.Attrs) > 0 {
			attrs = make([]keyValue, 0, len(sp.Attrs))
			for _, a := range sp.Attrs {
				if kv, ok := encodeAttr(a); ok {
					attrs = append(attrs, kv)
				}
			}
		}
		spans = append(spans, otlpSpan{
			TraceID:           sp.TraceID,
			SpanID:            sp.SpanID,
			ParentSpanID:      sp.ParentSpanID,
			Name:              sp.Name,
			Kind:              int(sp.Kind),
			StartTimeUnixNano: formatUnixNano(sp.Start),
			EndTimeUnixNano:   formatUnixNano(sp.End),
			Attributes:        attrs,
			Status:            st,
		})
	}
	return exportTraceRequest{
		ResourceSpans: []resourceSpans{
			{
				Resource: resource{Attributes: e.resourceAttrs},
				ScopeSpans: []scopeSpans{
					{
						Scope: instrumentationScope{
							Name:    "mochy/obs",
							Version: e.cfg.Version,
						},
						Spans: spans,
					},
				},
			},
		},
	}
}

func formatUnixNano(t time.Time) string {
	if t.IsZero() {
		return "0"
	}
	return strconv.FormatInt(t.UnixNano(), 10)
}

func strKV(k, v string) keyValue {
	return keyValue{Key: k, Value: anyValue{StringValue: &v}}
}

func encodeAttr(a obs.Attr) (keyValue, bool) {
	if a.Key == "" {
		return keyValue{}, false
	}
	switch a.Kind {
	case obs.AttrString:
		v := a.Str
		return keyValue{Key: a.Key, Value: anyValue{StringValue: &v}}, true
	case obs.AttrInt:
		v := strconv.FormatInt(a.Int, 10)
		return keyValue{Key: a.Key, Value: anyValue{IntValue: &v}}, true
	case obs.AttrBool:
		v := a.Bool
		return keyValue{Key: a.Key, Value: anyValue{BoolValue: &v}}, true
	default:
		return keyValue{}, false
	}
}

func truncateUTF8(s string, maxBytes int) string {
	if maxBytes <= 0 {
		return ""
	}
	if len(s) <= maxBytes {
		return s
	}
	cut := 0
	for i := range s {
		if i > maxBytes {
			break
		}
		cut = i
	}
	return s[:cut]
}

// otlpInt64 decodes protojson int64 values encoded as either a JSON number or
// a quoted decimal string.
type otlpInt64 int64

func (n *otlpInt64) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || bytes.Equal(data, []byte("null")) {
		*n = 0
		return nil
	}
	if len(data) >= 2 && data[0] == '"' && data[len(data)-1] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		if s == "" {
			*n = 0
			return nil
		}
		v, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return err
		}
		*n = otlpInt64(v)
		return nil
	}
	v, err := strconv.ParseInt(string(data), 10, 64)
	if err != nil {
		return err
	}
	*n = otlpInt64(v)
	return nil
}

type exportTraceResponse struct {
	PartialSuccess *struct {
		RejectedSpans otlpInt64 `json:"rejectedSpans"`
		ErrorMessage  string    `json:"errorMessage"`
	} `json:"partialSuccess"`
}

type exportTraceRequest struct {
	ResourceSpans []resourceSpans `json:"resourceSpans"`
}

type resourceSpans struct {
	Resource   resource     `json:"resource"`
	ScopeSpans []scopeSpans `json:"scopeSpans"`
}

type resource struct {
	Attributes []keyValue `json:"attributes"`
}

type scopeSpans struct {
	Scope instrumentationScope `json:"scope"`
	Spans []otlpSpan           `json:"spans"`
}

type instrumentationScope struct {
	Name    string `json:"name"`
	Version string `json:"version,omitempty"`
}

type otlpSpan struct {
	TraceID           string     `json:"traceId"`
	SpanID            string     `json:"spanId"`
	ParentSpanID      string     `json:"parentSpanId,omitempty"`
	Name              string     `json:"name"`
	Kind              int        `json:"kind"`
	StartTimeUnixNano string     `json:"startTimeUnixNano"`
	EndTimeUnixNano   string     `json:"endTimeUnixNano"`
	Attributes        []keyValue `json:"attributes,omitempty"`
	Status            spanStatus `json:"status"`
}

type spanStatus struct {
	Code    int    `json:"code"`
	Message string `json:"message,omitempty"`
}

type keyValue struct {
	Key   string   `json:"key"`
	Value anyValue `json:"value"`
}

type anyValue struct {
	StringValue *string `json:"stringValue,omitempty"`
	IntValue    *string `json:"intValue,omitempty"`
	BoolValue   *bool   `json:"boolValue,omitempty"`
}
