package loop

import (
	"errors"
	"strings"
)

// causeText is err's text without the layers around a failure: a model
// failure's own prefix (model/app CallError, the host's bind failure) and
// eino's node and graph errors, whose text adds a node path. Each layer is
// judged by the outermost value only: errors.As would jump to a deeper
// layer of the same shape and skip the text between. A plain %w wrap is
// kept; errors.Is still selects a fixed text through it.
func causeText(err error) string {
	for {
		next := strippedLayer(err)
		if next == nil {
			return err.Error()
		}
		err = next
	}
}

// strippedLayer is what err wraps when err is a layer causeText removes,
// else nil.
func strippedLayer(err error) error {
	if _, ok := err.(ModelFailure); ok {
		return errors.Unwrap(err)
	}
	if s := err.Error(); strings.HasPrefix(s, "[NodeRunError] ") || strings.HasPrefix(s, "[GraphRunError] ") {
		return errors.Unwrap(err)
	}
	return nil
}
