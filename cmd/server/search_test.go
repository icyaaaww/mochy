package main

import (
	"strings"
	"testing"

	"github.com/mochyai/mochy/internal/kernel"
)

// The old web.provider switch (cmd/server/main.go:367-385): no backend is
// silent; firecrawl, in any case, needs a key and then serves search and
// fetch; anything else is reported and left off. Without a backend the
// server starts without web search, fetching directly.
func TestSearcher(t *testing.T) {
	key := kernel.NewSecret("fc-x")
	for _, tc := range []struct {
		name   string
		c      searchConfig
		linked bool
		off    string
	}{
		{"none", searchConfig{}, false, ""},
		{"firecrawl", searchConfig{Backend: "firecrawl", APIKey: key}, true, ""},
		{"any case", searchConfig{Backend: "FireCrawl", APIKey: key, BaseURL: "https://fc.example"}, true, ""},
		{"no key", searchConfig{Backend: "firecrawl"}, false, `web search backend "firecrawl": no API key`},
		{"unknown", searchConfig{Backend: "brave", APIKey: key}, false, `web search backend "brave": not linked`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, f, off := tc.c.backend()
			if (s != nil) != tc.linked || (f != nil) != tc.linked || !strings.HasPrefix(off, tc.off) || (tc.off == "") != (off == "") {
				t.Fatalf("searcher %v, fetcher %v, off %q", s, f, off)
			}
			if strings.Contains(off, "fc-x") {
				t.Fatalf("the key is in %q", off)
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
