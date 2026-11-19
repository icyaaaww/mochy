package domain

import (
	"reflect"
	"testing"
)

// The recorded refusals of the old probe testdata, inline.
const (
	msBad     = `{"error":{"message":"Invalid Authentication","type":"invalid_authentication_error"}}`
	antRegion = "{\n \"error\": {\n  \"type\": \"forbidden\",\n  \"message\": \"Request not allowed\"\n }\n}"
	gemBad    = `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT",
"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"API_KEY_INVALID","domain":"googleapis.com"}]}}`
)

// Port of the old probe TestClassify: what the user is told, from recorded
// and documented refusals.
func TestClassify(t *testing.T) {
	for _, tt := range []struct {
		status int
		body   string
		kind   ProbeKind
	}{
		{401, msBad, ProbeAuth},
		{403, `{"error":{"message":"Forbidden"}}`, ProbeAuth},
		{403, antRegion, ProbeRegion},
		{403, `{"error":{"code":"unsupported_country_region_territory"}}`, ProbeRegion},
		{400, gemBad, ProbeAuth},
		{400, `{"error":{"message":"bad request"}}`, ProbeHTTP},
		{402, `{"error":{"code":"payment_required"}}`, ProbeQuota},
		{429, `{"error":{"code":"credit_balance_exhausted"}}`, ProbeQuota},
		{429, `{"error":{"type":"exceeded_current_quota_error"}}`, ProbeQuota},
		{429, `{"error":{"message":"rate limited"}}`, ProbeHTTP},
		{500, `oops`, ProbeHTTP},
		{302, ``, ProbeHTTP},
	} {
		if got := ClassifyProbe(tt.status, []byte(tt.body)); got.Kind != tt.kind || got.Status != tt.status {
			t.Errorf("%d %.40s: %+v, want %s", tt.status, tt.body, got, tt.kind)
		}
	}
}

// Port of the old probe TestJudge: the key decides by every request that
// carried it, and a 2xx wins.
func TestJudge(t *testing.T) {
	auth401 := &ProbeError{Kind: ProbeAuth, Status: 401}
	quota := &ProbeError{Kind: ProbeQuota, Status: 402}
	net := &ProbeError{Kind: ProbeNetwork}
	for _, tt := range []struct {
		name string
		all  []ProbeOutcome
		auth ProbeAuthResult
		err  *ProbeError
	}{
		{"ok wins over a refusal", []ProbeOutcome{{Keyed: true, Err: auth401}, {Keyed: true, OK: true}}, AuthOK, nil},
		{"ok with spent balance", []ProbeOutcome{{Keyed: true, OK: true}, {Keyed: true, Err: quota}}, AuthOK, quota},
		{"refused", []ProbeOutcome{{Keyed: true, Err: auth401}, {Keyed: true, Err: net}}, AuthInvalid, auth401},
		{"unkeyed 401 judges nothing", []ProbeOutcome{{Err: auth401}}, AuthUnknown, nil},
		{"unreachable", []ProbeOutcome{{Keyed: true, Err: net}}, AuthUnknown, net},
		{"nothing asked", nil, AuthUnknown, nil},
	} {
		auth, err := JudgeProbe(tt.all)
		if auth != tt.auth || !reflect.DeepEqual(err, tt.err) {
			t.Errorf("%s: %s %+v", tt.name, auth, err)
		}
	}
}
