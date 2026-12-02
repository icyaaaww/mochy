package httpapi

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/run/domain"
)

func TestNativeImageAdmissionErrorCodes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		err      error
		wantCode string
		wantMsg  string
	}{
		{
			name:     "agent mode unsupported",
			err:      fmt.Errorf("%w: model t2i-model does not support agent mode", domain.ErrModelAgentUnsupported),
			wantCode: "model_agent_unsupported",
			wantMsg:  "model t2i-model does not support agent mode",
		},
		{
			name:     "invalid image params from run domain",
			err:      fmt.Errorf("%w: %w: unsupported aspect_ratio \"99:1\"", domain.ErrInvalidImageParams, modeldomain.ErrInvalidImageParams),
			wantCode: "invalid_image_params",
			wantMsg:  "unsupported aspect_ratio",
		},
		{
			name:     "model image unsupported",
			err:      fmt.Errorf("%w: model t2i-model does not support image input", domain.ErrModelImageUnsupported),
			wantCode: "model_image_unsupported",
			wantMsg:  "does not support image input",
		},
		{
			name:     "dynamic per-model image cap wording",
			err:      fmt.Errorf("%w: max 3", domain.ErrImageTooMany),
			wantCode: "binary_part_too_many",
			wantMsg:  "max 3",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, code, msg := classifyError(tc.err)
			if status != http.StatusBadRequest || code != tc.wantCode || !strings.Contains(msg, tc.wantMsg) {
				t.Fatalf("classifyError(%v) = (%d, %q, %q), want (400, %q, contains %q)", tc.err, status, code, msg, tc.wantCode, tc.wantMsg)
			}
		})
	}
}
