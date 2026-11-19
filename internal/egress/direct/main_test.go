package direct_test

import (
	"os"
	"testing"
)

// The open pool reads the proxy from the environment once per process; a
// developer shell's proxy would answer the fake hosts itself, so the tests run
// with none.
func TestMain(m *testing.M) {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		os.Unsetenv(k)
	}
	os.Exit(m.Run())
}
