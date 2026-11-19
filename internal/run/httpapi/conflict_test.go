package httpapi

import (
	"fmt"
	"net/http"
	"testing"

	"github.com/mochyai/mochy/internal/store"
)

func TestRepeatedSendNowConflictIs409(t *testing.T) {
	if got := status(fmt.Errorf("send now: %w", store.ErrVersionConflict)); got != http.StatusConflict {
		t.Fatalf("status %d, want 409", got)
	}
}
