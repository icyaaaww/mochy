// Package otlp implements a pure-stdlib batched OTLP/HTTP JSON trace exporter.
package otlp

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/mochyai/mochy/internal/kernel"
)

var (
	// EndpointEnvVars lists the OTLP trace endpoint environment variables in
	// precedence order.
	EndpointEnvVars = []string{
		"MOCHY_OTLP_ENDPOINT",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
		"OTEL_EXPORTER_OTLP_ENDPOINT",
	}
	// HeadersEnvVars lists the OTLP trace header environment variables in
	// precedence order.
	HeadersEnvVars = []string{
		"MOCHY_OTLP_HEADERS",
		"OTEL_EXPORTER_OTLP_TRACES_HEADERS",
		"OTEL_EXPORTER_OTLP_HEADERS",
	}
	// ServiceNameEnvVars lists the OTLP resource service.name environment
	// variables in precedence order.
	ServiceNameEnvVars = []string{
		"MOCHY_OTLP_SERVICE_NAME",
		"OTEL_SERVICE_NAME",
	}
)

// RawConfig holds raw OTLP endpoint and header inputs before parsing and
// validation.
type RawConfig struct {
	Endpoint       string
	TracesEndpoint string
	Headers        kernel.Secret
	ServiceName    string
	DefaultService string
}

// RawFromFlagsAndEnv builds a RawConfig from CLI flag values (with *Given
// indicating whether each flag was explicitly set on the command line) and
// getenv, using EndpointEnvVars, HeadersEnvVars, and ServiceNameEnvVars
// precedence.
func RawFromFlagsAndEnv(
	endpointFlag string, endpointGiven bool,
	headersFlag string, headersGiven bool,
	serviceFlag string, serviceGiven bool,
	defaultService string,
	getenv func(string) string,
) RawConfig {
	raw := RawConfig{DefaultService: defaultService}
	switch {
	case endpointGiven:
		raw.Endpoint = endpointFlag
	case getenv(EndpointEnvVars[0]) != "":
		raw.Endpoint = getenv(EndpointEnvVars[0])
	case getenv(EndpointEnvVars[1]) != "":
		raw.TracesEndpoint = getenv(EndpointEnvVars[1])
	default:
		raw.Endpoint = getenv(EndpointEnvVars[2])
	}
	headers := headersFlag
	if !headersGiven {
		headers = firstEnv(getenv, HeadersEnvVars)
	}
	if headers != "" {
		raw.Headers = kernel.NewSecret(headers)
	}
	service := serviceFlag
	if !serviceGiven {
		service = firstEnv(getenv, ServiceNameEnvVars)
	}
	raw.ServiceName = service
	return raw
}

func firstEnv(getenv func(string) string, keys []string) string {
	for _, k := range keys {
		if v := getenv(k); v != "" {
			return v
		}
	}
	return ""
}

// Config is the validated configuration for an OTLP/HTTP JSON trace exporter.
type Config struct {
	Endpoint      string
	Headers       map[string]string
	ServiceName   string
	InstanceID    string
	Version       string
	Form          string
	Engine        string
	BatchSize     int
	FlushInterval time.Duration
	Timeout       time.Duration
	Client        *http.Client
}

// RedactedEndpoint returns the configured endpoint with any userinfo, query
// string, and fragment stripped so it is safe to log. Returns "" when c is
// nil, Endpoint is empty, or Endpoint is unparseable.
func (c *Config) RedactedEndpoint() string {
	if c == nil {
		return ""
	}
	raw := strings.TrimSpace(c.Endpoint)
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}

// ResolveConfig validates raw OTLP settings and returns a non-nil *Config when
// tracing export is configured, or (nil, nil) when disabled.
// Error messages never echo credentials or header values.
func ResolveConfig(raw RawConfig) (*Config, error) {
	tracesEP := strings.TrimSpace(raw.TracesEndpoint)
	baseEP := strings.TrimSpace(raw.Endpoint)

	var chosen string
	var isTracesSpecific bool
	switch {
	case tracesEP != "":
		chosen = tracesEP
		isTracesSpecific = true
	case baseEP != "":
		chosen = baseEP
	default:
		return nil, nil
	}

	u, err := parseEndpointURL(chosen)
	if err != nil {
		return nil, err
	}
	if !isTracesSpecific && !strings.HasSuffix(u.Path, "/v1/traces") {
		u.Path = strings.TrimRight(u.Path, "/") + "/v1/traces"
	}

	headers, err := parseHeaders(raw.Headers.Reveal())
	if err != nil {
		return nil, err
	}

	svc := strings.TrimSpace(raw.ServiceName)
	if svc == "" {
		svc = strings.TrimSpace(raw.DefaultService)
	}
	if svc == "" {
		svc = "mochy"
	}

	return &Config{
		Endpoint:    u.String(),
		Headers:     headers,
		ServiceName: svc,
	}, nil
}

func parseEndpointURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		// Never echo raw URL in case it contained embedded credentials.
		return nil, errors.New("obs/otlp: invalid endpoint URL")
	}
	if u.User != nil {
		return nil, errors.New("obs/otlp: otlp endpoint must not contain credentials")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, errors.New("obs/otlp: endpoint scheme must be http or https")
	}
	if u.Host == "" || u.Hostname() == "" {
		return nil, errors.New("obs/otlp: endpoint host is required")
	}
	return u, nil
}

func parseHeaders(raw string) (map[string]string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, nil
	}
	headers := make(map[string]string)
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return nil, errors.New("obs/otlp: invalid header entry, expected key=value")
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		if !isValidHeaderKey(k) {
			return nil, errors.New("obs/otlp: invalid header name")
		}
		val, err := url.PathUnescape(v)
		if err != nil {
			return nil, errors.New("obs/otlp: invalid percent-encoding in header value")
		}
		if strings.ContainsAny(val, "\r\n") {
			return nil, errors.New("obs/otlp: header value contains CR or LF")
		}
		headers[k] = val
	}
	return headers, nil
}

// isValidHeaderKey checks RFC 7230 field-name (1*tchar).
func isValidHeaderKey(k string) bool {
	if len(k) == 0 {
		return false
	}
	for i := range len(k) {
		b := k[i]
		if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') {
			continue
		}
		switch b {
		case '!', '#', '$', '%', '&', '\'', '*', '+', '-', '.', '^', '_', '`', '|', '~':
			continue
		default:
			return false
		}
	}
	return true
}
