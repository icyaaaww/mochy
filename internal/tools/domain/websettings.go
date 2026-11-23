package domain

import (
	"errors"
	"fmt"
	"slices"
)

// SearchMethod is how a user's WebSearch calls are served.
type SearchMethod string

const (
	// SearchAuto is the default: the deployment's hosted provider when it
	// has one, else the conversation model's built-in search.
	SearchAuto SearchMethod = "auto"
	// SearchByModel: a model's built-in search, WebSettings.Model's or,
	// when that is empty, the conversation's.
	SearchByModel SearchMethod = "model"
	// SearchByProvider: the hosted provider WebSettings.Provider names,
	// with the user's own key for it.
	SearchByProvider SearchMethod = "provider"
)

// FetchMethod is how a user's WebFetch calls are served.
type FetchMethod string

const (
	// FetchAuto is the default: the deployment's hosted provider when it
	// has one that fetches, else the server fetches the page itself.
	FetchAuto FetchMethod = "auto"
	// FetchDirect: the server fetches the page itself, behind the dial
	// guard, whatever the deployment has.
	FetchDirect FetchMethod = "direct"
	// FetchByProvider: the hosted provider WebSettings.FetchProvider
	// names, with the user's own key for it.
	FetchByProvider FetchMethod = "provider"
)

// The hosted providers a user may choose, each list in alphabetical order:
// none is recommended over another. KeyProviders are those a key can be
// saved for, both lists in one: a provider that searches and fetches has
// one key.
var (
	SearchProviders = []string{"brave", "deepseek", "exa", "firecrawl", "tavily"}
	FetchProviders  = []string{"deepseek", "exa", "firecrawl", "jina", "tavily"}
	KeyProviders    = slices.Compact(slices.Sorted(slices.Values(slices.Concat(SearchProviders, FetchProviders))))
)

// ErrInvalidWebSettings rejects settings a user cannot store.
var ErrInvalidWebSettings = errors.New("tools: invalid web settings")

// WebSettings are one user's choice of who searches and who fetches.
// Model is the client key of the model chosen for SearchByModel, empty for
// the conversation's; Provider the provider chosen for SearchByProvider,
// FetchProvider the one for FetchByProvider. All are kept whatever the
// methods, so switching back finds them.
type WebSettings struct {
	Method        SearchMethod
	Model         string
	Provider      string
	Fetch         FetchMethod
	FetchProvider string
}

// DefaultWeb is the settings of a user who never chose.
var DefaultWeb = WebSettings{Method: SearchAuto, Fetch: FetchAuto}

// Check reports why s cannot be stored: an unknown method or provider, or
// a provider method with no provider chosen.
func (s WebSettings) Check() error {
	switch s.Method {
	case SearchAuto, SearchByModel, SearchByProvider:
	default:
		return fmt.Errorf("%w: unknown method %q", ErrInvalidWebSettings, s.Method)
	}
	switch s.Fetch {
	case FetchAuto, FetchDirect, FetchByProvider:
	default:
		return fmt.Errorf("%w: unknown fetch method %q", ErrInvalidWebSettings, s.Fetch)
	}
	if err := checkChoice("search", SearchProviders, s.Provider, s.Method == SearchByProvider); err != nil {
		return err
	}
	return checkChoice("fetch", FetchProviders, s.FetchProvider, s.Fetch == FetchByProvider)
}

// checkChoice reports a provider not in providers, or none when needed.
func checkChoice(what string, providers []string, name string, needed bool) error {
	switch {
	case name == "" && needed:
		return fmt.Errorf("%w: the %s provider method needs a provider", ErrInvalidWebSettings, what)
	case name != "" && !slices.Contains(providers, name):
		return fmt.Errorf("%w: unknown %s provider %q", ErrInvalidWebSettings, what, name)
	}
	return nil
}

// CheckKeyProvider reports whether a key can be saved for name.
func CheckKeyProvider(name string) error {
	return checkChoice("key", KeyProviders, name, true)
}
