package app

import "strings"

// textLinkRefused is what an upstream answers when it cannot fetch an image
// URL it was sent (old internal/biz/model_retry.go cannotFetchImageURL).
const textLinkRefused = "Cannot fetch content from the provided URL"

// linkRefused reports a failure of an attempt that sent a signed image
// link and whose upstream could not fetch it: the retry sends the images
// inline (Decide).
func (a *attempt) linkRefused(err error) bool {
	if !a.linked {
		return false
	}
	return strings.Contains(err.Error(), textLinkRefused) || strings.Contains(string(a.obs.ErrBody), textLinkRefused)
}
