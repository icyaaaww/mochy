package wire

import (
	"os"
	"testing"

	"github.com/mochyai/mochy/internal/store/storetest/matrix"
)

// Developer shell proxy variables would route direct WebFetch tests through
// a local proxy; clear them upfront so individual tests control HTTP(S)_PROXY.
func TestMain(m *testing.M) {
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		os.Unsetenv(k)
	}
	os.Exit(matrix.Main(m))
}
