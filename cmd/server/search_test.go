package main

import (
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// The old web.provider switch (cmd/server/main.go:367-385), now for fetch
// as well: no backend is silent; a linked backend, named in any case, needs
// a key and is then reported by its lowercase name; one that does not do
// what it is named for, and anything unlinked, is reported and left off.
// Without a fetch backend the search backend fetches when it can; a fetch
// backend that is the search backend borrows its key.
func TestWebBackends(t *testing.T) {
	key := kernel.NewSecret("fc-x")
	c := func(backend string, k kernel.Secret) searchConfig { return searchConfig{Backend: backend, APIKey: k} }
	for _, tc := range []struct {
		name                    string
		search, fetch           searchConfig
		wantSearch, wantFetch   string
		hasSearcher, hasFetcher bool
		off                     []string
	}{
		{"none", searchConfig{}, searchConfig{}, "", "", false, false, nil},
		{"firecrawl fetches too", c("firecrawl", key), searchConfig{}, "firecrawl", "firecrawl", true, true, nil},
		{"any case", c("FireCrawl", key), searchConfig{}, "firecrawl", "firecrawl", true, true, nil},
		{"no key", c("firecrawl", kernel.Secret{}), searchConfig{}, "", "", false, false, []string{`web search backend "firecrawl": no API key`}},
		{"brave searches only", c("Brave", key), searchConfig{}, "brave", "", true, false, nil},
		{"deepseek fetches too", c("deepseek", key), searchConfig{}, "deepseek", "deepseek", true, true, nil},
		{"exa fetches too", c("exa", key), searchConfig{}, "exa", "exa", true, true, nil},
		{"exa with direct fetch", c("exa", key), c("direct", kernel.Secret{}), "exa", "", true, false, nil},
		{"tavily fetches too", c("tavily", key), searchConfig{}, "tavily", "tavily", true, true, nil},
		{"jina does not search", c("jina", key), searchConfig{}, "", "", false, false, []string{`web search backend "jina": does not search`}},
		{"jina does not search even without key", c("jina", kernel.Secret{}), searchConfig{}, "", "", false, false, []string{`web search backend "jina": does not search`}},
		{"unknown", c("bing", key), searchConfig{}, "", "", false, false, []string{`web search backend "bing": not linked (only brave, deepseek, exa, firecrawl, tavily are)`}},
		{"fetch apart", c("brave", key), c("Jina", kernel.NewSecret("j")), "brave", "jina", true, true, nil},
		{"fetch only", searchConfig{}, c("firecrawl", key), "", "firecrawl", false, true, nil},
		{"fetch borrows the search key", c("exa", key), c("EXA", kernel.Secret{}), "exa", "exa", true, true, nil},
		{"fetch no key", c("brave", key), c("jina", kernel.Secret{}), "brave", "", true, false, []string{`web fetch backend "jina": no API key`}},
		{"brave does not fetch", searchConfig{}, c("brave", key), "", "", false, false, []string{`web fetch backend "brave": does not fetch`}},
		{"brave does not fetch even without key", searchConfig{}, c("brave", kernel.Secret{}), "", "", false, false, []string{`web fetch backend "brave": does not fetch`}},
		{"both off", c("bing", key), c("bing", key), "", "", false, false,
			[]string{`web search backend "bing": not linked (only brave, deepseek, exa, firecrawl, tavily are)`, `web fetch backend "bing": not linked (only deepseek, exa, firecrawl, jina, tavily are)`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, off := webBackends(tc.search, tc.fetch)
			if d.SearchName != tc.wantSearch || d.FetchName != tc.wantFetch || (d.Search != nil) != tc.hasSearcher || (d.Fetch != nil) != tc.hasFetcher {
				t.Fatalf("deployment %+v", d)
			}
			if len(off) != len(tc.off) {
				t.Fatalf("off %q, want %q", off, tc.off)
			}
			for i, o := range off {
				if !strings.HasPrefix(o, tc.off[i]) || strings.Contains(o, "fc-x") {
					t.Fatalf("off %q, want %q without the key", o, tc.off[i])
				}
			}
		})
	}
}

// MOCHY_SEARCH_API_KEY wins over the old WEB_API_KEY, which wins over the
// file's web.api_key.
func TestSearchAPIKeyOrder(t *testing.T) {
	file := &deployFile{}
	file.Web.APIKey = "from-file"
	env := map[string]string{"MOCHY_SEARCH_API_KEY": "new", "WEB_API_KEY": "old"}
	for _, want := range []string{"new", "old", "from-file", ""} {
		if got := searchAPIKey(func(k string) string { return env[k] }, file).Reveal(); got != want {
			t.Fatalf("key %q, want %q", got, want)
		}
		switch want {
		case "new":
			delete(env, "MOCHY_SEARCH_API_KEY")
		case "old":
			delete(env, "WEB_API_KEY")
		case "from-file":
			file = nil
		}
	}
}

// MOCHY_FETCH_API_KEY wins over the file's web.fetch_api_key.
func TestFetchAPIKeyOrder(t *testing.T) {
	file := &deployFile{}
	file.Web.FetchAPIKey = "from-file"
	env := map[string]string{"MOCHY_FETCH_API_KEY": "new"}
	get := func(k string) string { return env[k] }
	if got := fetchAPIKey(get, file).Reveal(); got != "new" {
		t.Fatalf("key %q, want new", got)
	}
	delete(env, "MOCHY_FETCH_API_KEY")
	if got := fetchAPIKey(get, file).Reveal(); got != "from-file" {
		t.Fatalf("key %q, want from-file", got)
	}
	if got := fetchAPIKey(get, nil).Reveal(); got != "" {
		t.Fatalf("key %q, want none", got)
	}
}
