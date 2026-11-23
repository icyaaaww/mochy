package wire

import (
	"errors"

	"github.com/mochyai/mochy/internal/kernel"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/brave"
	"github.com/mochyai/mochy/internal/tools/web/deepseek"
	"github.com/mochyai/mochy/internal/tools/web/exa"
	"github.com/mochyai/mochy/internal/tools/web/firecrawl"
	"github.com/mochyai/mochy/internal/tools/web/jina"
	"github.com/mochyai/mochy/internal/tools/web/tavily"
)

// ErrHostedNotLinked: OpenHosted was given a name no linked provider has.
var ErrHostedNotLinked = errors.New("wire: hosted web provider not linked")

// hostedProvider is one linked hosted provider: what roles it supports and
// how to open it with a key and base URL ("" for its default).
type hostedProvider struct {
	search bool
	fetch  bool
	open   func(key kernel.Secret, baseURL string) (web.Searcher, web.Fetcher, error)
}

// hosted are the hosted web providers this module links, by name: Brave
// only searches, Jina only fetches, the rest do both.
var hosted = map[string]hostedProvider{
	"brave": {search: true, open: func(k kernel.Secret, u string) (web.Searcher, web.Fetcher, error) {
		b, err := brave.New(brave.Config{APIKey: k, BaseURL: u})
		if err != nil {
			return nil, nil, err
		}
		return b, nil, nil
	}},
	"deepseek": {search: true, fetch: true, open: func(k kernel.Secret, u string) (web.Searcher, web.Fetcher, error) {
		b, err := deepseek.New(deepseek.Config{APIKey: k, BaseURL: u})
		if err != nil {
			return nil, nil, err
		}
		return b, b, nil
	}},
	"exa": {search: true, fetch: true, open: func(k kernel.Secret, u string) (web.Searcher, web.Fetcher, error) {
		b, err := exa.New(exa.Config{APIKey: k, BaseURL: u})
		if err != nil {
			return nil, nil, err
		}
		return b, b, nil
	}},
	"firecrawl": {search: true, fetch: true, open: func(k kernel.Secret, u string) (web.Searcher, web.Fetcher, error) {
		b, err := firecrawl.New(firecrawl.Config{APIKey: k, BaseURL: u})
		if err != nil {
			return nil, nil, err
		}
		return b, b, nil
	}},
	"jina": {fetch: true, open: func(k kernel.Secret, u string) (web.Searcher, web.Fetcher, error) {
		b, err := jina.New(jina.Config{APIKey: k, BaseURL: u})
		if err != nil {
			return nil, nil, err
		}
		return nil, b, nil
	}},
	"tavily": {search: true, fetch: true, open: func(k kernel.Secret, u string) (web.Searcher, web.Fetcher, error) {
		b, err := tavily.New(tavily.Config{APIKey: k, BaseURL: u})
		if err != nil {
			return nil, nil, err
		}
		return b, b, nil
	}},
}

// OpenHosted opens the hosted provider name with key at baseURL ("" for
// its default): its searcher and fetcher, nil for what it does not do.
// Without a key it fails with that provider's error; an unknown name is
// ErrHostedNotLinked. A binary opens its deployment's defaults with it.
func OpenHosted(name string, key kernel.Secret, baseURL string) (web.Searcher, web.Fetcher, error) {
	p, ok := hosted[name]
	if !ok {
		return nil, nil, ErrHostedNotLinked
	}
	return p.open(key, baseURL)
}

// hostedForUsers opens the providers a user may choose with their own key,
// at each provider's default endpoint: a user names no address the server
// would connect to.
func hostedForUsers() toolsapp.HostedProviders {
	h := toolsapp.HostedProviders{
		Search: map[string]func(kernel.Secret) (web.Searcher, error){},
		Fetch:  map[string]func(kernel.Secret) (web.Fetcher, error){},
	}
	for name, p := range hosted {
		if p.search {
			h.Search[name] = func(k kernel.Secret) (web.Searcher, error) {
				s, _, err := p.open(k, "")
				return s, err
			}
		}
		if p.fetch {
			h.Fetch[name] = func(k kernel.Secret) (web.Fetcher, error) {
				_, f, err := p.open(k, "")
				return f, err
			}
		}
	}
	return h
}
