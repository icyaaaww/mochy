package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	convapp "github.com/mochyai/mochy/internal/conversation/app"
	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
)

// The conversation errors a delete returns keep the statuses the other
// conversation routes give them; any other error falls to run's mapping.
func TestDeleteStatus(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		err  error
		want int
	}{
		{convdomain.ErrForbidden, http.StatusNotFound},
		{convdomain.ErrTreeNotFound, http.StatusNotFound},
		{convdomain.ErrBranchDeleted, http.StatusNotFound},
		{convdomain.ErrTreeDeleted, http.StatusNotFound},
		{fmt.Errorf("delete: %w", convapp.ErrForkRace), http.StatusConflict},
		{convdomain.ErrMetaVersionConflict, http.StatusConflict},
		{errors.New("db down"), 0},
	} {
		if got := deleteStatus(c.err); got != c.want {
			t.Errorf("deleteStatus(%v) = %d, want %d", c.err, got, c.want)
		}
	}
}
