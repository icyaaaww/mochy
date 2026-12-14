package domain_test

import (
	"testing"

	"github.com/mochyai/mochy/internal/tools/domain"
)

func TestTransferDetailsKeepsRemainderLast(t *testing.T) {
	files := []string{"z", "a"}
	if got := domain.TransferDetails(files, 4); got != "a\nz\n... and 2 more" {
		t.Fatalf("details = %q", got)
	}
	if files[0] != "z" || files[1] != "a" {
		t.Fatalf("reordered input: %q", files)
	}
}
