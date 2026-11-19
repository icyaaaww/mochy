package app_test

import (
	"os"
	"testing"

	"github.com/mochyai/mochy/internal/store/storetest/matrix"
	"github.com/mochyai/mochy/internal/testkit"
)

func TestMain(m *testing.M) { os.Exit(testkit.NoLeaks(func() int { return matrix.Main(m) })) }
