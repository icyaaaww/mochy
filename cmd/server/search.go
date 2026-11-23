package main

import (
	"slices"
	"strconv"
	"strings"

	"github.com/mochyai/mochy/internal/host/wire"
	"github.com/mochyai/mochy/internal/kernel"
	toolsapp "github.com/mochyai/mochy/internal/tools/app"
	toolsdomain "github.com/mochyai/mochy/internal/tools/domain"
	"github.com/mochyai/mochy/internal/tools/web"
)

// searchConfig is one hosted provider of the web block. Search is the old
// block: provider (here the search backend), api_key and base_url, each
// also from MOCHY_SEARCH_* or the old WEB_* names. Fetch is new: the
// fetch_* keys of the same block or MOCHY_FETCH_*. A key is read from the
// file or the environment only, so it stays out of argv.
type searchConfig struct {
	Backend string
	BaseURL string
	APIKey  kernel.Secret
}

// searchAPIKeyEnv and fetchAPIKeyEnv are the names a key is read from,
// MOCHY_* first.
var (
	searchAPIKeyEnv = []string{"MOCHY_SEARCH_API_KEY", "WEB_API_KEY"}
	fetchAPIKeyEnv  = []string{"MOCHY_FETCH_API_KEY"}
)

func searchAPIKey(getenv func(string) string, file *deployFile) kernel.Secret {
	var fromFile string
	if file != nil {
		fromFile = file.Web.APIKey
	}
	return apiKey(getenv, searchAPIKeyEnv, fromFile)
}

func fetchAPIKey(getenv func(string) string, file *deployFile) kernel.Secret {
	var fromFile string
	if file != nil {
		fromFile = file.Web.FetchAPIKey
	}
	return apiKey(getenv, fetchAPIKeyEnv, fromFile)
}

func apiKey(getenv func(string) string, env []string, fromFile string) kernel.Secret {
	for _, k := range env {
		if v := getenv(k); v != "" {
			return kernel.NewSecret(v)
		}
	}
	if fromFile != "" {
		return kernel.NewSecret(fromFile)
	}
	return kernel.Secret{}
}

// webBackends are the deployment's default search and fetch providers and
// what was left off (the old server's web.provider switch, cmd/server/
// main.go:367-385, now for fetch as well). An empty backend is none and
// says nothing; an unknown one, one without a key, or one that does not do
// what it is named for is reported and left off. Without a fetch backend
// the search backend fetches when it can, as the old firecrawl did;
// --fetch-backend=direct turns off hosted fetching explicitly even when
// the search backend can fetch; a fetch backend that is the search backend
// takes its key and base URL when it names none. Without either a user on
// auto searches with the conversation's model and fetches directly. Names
// are matched without case.
func webBackends(search, fetch searchConfig) (toolsapp.Deployment, []string) {
	search.Backend = strings.ToLower(strings.TrimSpace(search.Backend))
	fetch.Backend = strings.ToLower(strings.TrimSpace(fetch.Backend))
	var (
		d   toolsapp.Deployment
		off []string
		sf  web.Fetcher
	)
	ok, s, f, reason := open(search, "search")
	if reason != "" {
		off = append(off, reason)
	}
	if ok {
		d.SearchName, d.Search, sf = search.Backend, s, f
	}
	switch {
	case fetch.Backend == "direct":
		return d, off
	case fetch.Backend == "":
		if sf != nil {
			d.FetchName, d.Fetch = search.Backend, sf
		}
		return d, off
	case fetch.Backend == search.Backend:
		if fetch.APIKey.Reveal() == "" {
			fetch.APIKey = search.APIKey
		}
		if fetch.BaseURL == "" {
			fetch.BaseURL = search.BaseURL
		}
	}
	if ok, _, f, reason := open(fetch, "fetch"); ok {
		d.FetchName, d.Fetch = fetch.Backend, f
	} else if reason != "" {
		off = append(off, reason)
	}
	return d, off
}

// open is c's provider for role ("search" or "fetch"): whether it serves
// the role, with its searcher and fetcher, or why it is off. Unknown
// names, unsupported roles and missing keys are checked in that order so
// a provider that does not serve role never reports a missing key.
func open(c searchConfig, role string) (bool, web.Searcher, web.Fetcher, string) {
	if c.Backend == "" {
		return false, nil, nil, ""
	}
	prefix := "web " + role + " backend " + strconv.Quote(c.Backend) + ": "
	allowed := roleProviders[role]
	switch {
	case !slices.Contains(toolsdomain.KeyProviders, c.Backend):
		return false, nil, nil, prefix + "not linked (only " + strings.Join(allowed, ", ") + " are); web " + role + " backend disabled"
	case !slices.Contains(allowed, c.Backend):
		return false, nil, nil, prefix + "does not " + role + "; web " + role + " backend disabled"
	case c.APIKey.Reveal() == "":
		return false, nil, nil, prefix + "no API key (" + keyNames[role] + "); web " + role + " backend disabled"
	}
	s, f, err := wire.OpenHosted(c.Backend, c.APIKey, c.BaseURL)
	if err != nil {
		return false, nil, nil, prefix + err.Error() + "; web " + role + " backend disabled"
	}
	return true, s, f, ""
}

// roleProviders are the hosted providers valid for each role.
var roleProviders = map[string][]string{
	"search": toolsdomain.SearchProviders,
	"fetch":  toolsdomain.FetchProviders,
}

// keyNames say where each role's key is read from.
var keyNames = map[string]string{
	"search": "web.api_key or MOCHY_SEARCH_API_KEY",
	"fetch":  "web.fetch_api_key or MOCHY_FETCH_API_KEY",
}
