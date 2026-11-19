package main

import (
	"strconv"
	"strings"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/tools/web"
	"github.com/mochyai/mochy/internal/tools/web/firecrawl"
)

// searchConfig is the old web block: provider (here the search backend),
// api_key and base_url, each also from MOCHY_SEARCH_* or the old WEB_*
// names. The key is read from the file or the environment only, so it
// stays out of argv.
type searchConfig struct {
	Backend string
	BaseURL string
	APIKey  kernel.Secret
}

// searchAPIKeyEnv are the names the key is read from, MOCHY_* first.
var searchAPIKeyEnv = []string{"MOCHY_SEARCH_API_KEY", "WEB_API_KEY"}

func searchAPIKey(getenv func(string) string, file *deployFile) kernel.Secret {
	for _, k := range searchAPIKeyEnv {
		if v := getenv(k); v != "" {
			return kernel.NewSecret(v)
		}
	}
	if file != nil && file.Web.APIKey != "" {
		return kernel.NewSecret(file.Web.APIKey)
	}
	return kernel.Secret{}
}

// backend is the web backend c names, which serves both search and fetch
// as the old one did, or why there is none (the old server's web.provider
// switch, cmd/server/main.go:367-385): an empty backend is none and says
// nothing; an unknown one, or firecrawl without a key, is reported and
// left off. Without one there is no WebSearch and WebFetch fetches
// directly. The name is matched without case.
func (c searchConfig) backend() (web.Searcher, web.Fetcher, string) {
	switch strings.ToLower(c.Backend) {
	case "":
		return nil, nil, ""
	case "firecrawl":
		b, err := firecrawl.New(firecrawl.Config{APIKey: c.APIKey, BaseURL: c.BaseURL})
		if err != nil {
			return nil, nil, "web search backend \"firecrawl\": no API key (web.api_key or MOCHY_SEARCH_API_KEY); web search disabled"
		}
		return b, b, ""
	}
	return nil, nil, disabledSearch(c.Backend)
}

// disabledSearch reports a search backend this binary does not link (the
// old server's unknown web.provider).
func disabledSearch(backend string) string {
	return "web search backend " + strconv.Quote(backend) + ": not linked (only firecrawl is); web search disabled"
}
