package app

import "strings"

// The refusal does not identify which URL failed in a mixed request.
const textLinkRefused = "Cannot fetch content from the provided URL"

func (a *attempt) linkRefused(err error) bool {
	if a.linked == 0 {
		return false
	}
	return strings.Contains(err.Error(), textLinkRefused) || strings.Contains(string(a.obs.ErrBody), textLinkRefused)
}
