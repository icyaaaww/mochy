package httpapi

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	convdomain "github.com/mochyai/mochy/internal/conversation/domain"
	envdomain "github.com/mochyai/mochy/internal/environment/domain"
	execapp "github.com/mochyai/mochy/internal/execution/app"
	inboxapp "github.com/mochyai/mochy/internal/inbox/app"
	inboxdomain "github.com/mochyai/mochy/internal/inbox/domain"
	modeldomain "github.com/mochyai/mochy/internal/model/domain"
	"github.com/mochyai/mochy/internal/run/app"
	"github.com/mochyai/mochy/internal/run/domain"
	"github.com/mochyai/mochy/internal/store"
)

func TestClassifyError(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"version conflict", fmt.Errorf("send now: %w", store.ErrVersionConflict), http.StatusConflict, "conflict"},
		{"slot busy", domain.ErrSlotBusy, http.StatusConflict, "RUN_ACTIVE"},
		{"not continuable", domain.ErrNotContinuable, http.StatusConflict, "not_continuable"},
		{"idempotency conflict", domain.ErrIdempotencyConflict, http.StatusConflict, "idempotency_conflict"},
		{"run cancelled", domain.ErrRunCancelled, http.StatusConflict, "run_cancelled"},
		{"run finished", domain.ErrRunFinished, http.StatusConflict, "run_finished"},
		{"admit key taken", app.ErrAdmitKeyTaken, http.StatusConflict, "admit_key_taken"},
		{"receipt delivered", domain.ErrReceiptDelivered, http.StatusConflict, "receipt_delivered"},
		{"inbox not pending", inboxdomain.ErrNotPending, http.StatusConflict, "inbox_not_pending"},
		{"inbox claimed", inboxdomain.ErrItemClaimed, http.StatusConflict, "inbox_not_pending"},
		{"exec not found", execapp.ErrNotFound, http.StatusNotFound, "not_found"},
		{"inbox not found", inboxapp.ErrNotFound, http.StatusNotFound, "not_found"},
		{"branch not found", convdomain.ErrBranchNotFound, http.StatusNotFound, "not_found"},
		{"inbox full", inboxdomain.ErrInboxFull, http.StatusTooManyRequests, "inbox_full"},
		{"item too large", inboxdomain.ErrItemTooLarge, http.StatusBadRequest, "item_too_large"},
		{"empty content", inboxdomain.ErrEmptyContent, http.StatusBadRequest, "empty_content"},
		{"invalid delivery", inboxdomain.ErrInvalidDelivery, http.StatusBadRequest, "invalid_delivery"},
		{"unknown channel", modeldomain.ErrUnknownChannel, http.StatusBadRequest, "unknown_channel"},
		{"foreign owner", envdomain.ErrForeignOwner, http.StatusForbidden, "forbidden"},
		{"image too many", domain.ErrImageTooMany, http.StatusBadRequest, "binary_part_too_many"},
		{"image too large", domain.ErrImageTooLarge, http.StatusBadRequest, "binary_part_too_large"},
		{"image total too large", domain.ErrImageTotalTooLarge, http.StatusBadRequest, "binary_total_too_large"},
		{"image mime required", domain.ErrImageMIMERequired, http.StatusBadRequest, "binary_mime_required"},
		{"image mime unsupported", domain.ErrImageMIME, http.StatusBadRequest, "binary_mime_unsupported"},
		{"image empty", domain.ErrImageEmpty, http.StatusBadRequest, "binary_data_empty"},
		{"image decode", domain.ErrImageDecode, http.StatusBadRequest, "binary_decode_failed"},
		{"image format", domain.ErrImageFormat, http.StatusBadRequest, "invalid_content"},
		{"image key forbidden", domain.ErrImageKeyForbidden, http.StatusBadRequest, "forbidden"},
		{"model image unsupported", domain.ErrModelImageUnsupported, http.StatusBadRequest, "model_image_unsupported"},
		{"unexpected", errors.New("boom"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			st, code, msg := classifyError(tc.err)
			if st != tc.wantStatus || code != tc.wantCode || msg == "" {
				t.Fatalf("classifyError(%v) = (%d, %q, %q), want (%d, %q, non-empty)",
					tc.err, st, code, msg, tc.wantStatus, tc.wantCode)
			}
		})
	}
}
