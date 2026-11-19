package fakeoai

import (
	"os"
	"testing"

	"github.com/mochyai/mochy/internal/testkit"
)

// Every handler, held or abandoned, must have returned once its test ended.
func TestMain(m *testing.M) { os.Exit(testkit.NoLeaks(m.Run)) }
