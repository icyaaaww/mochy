package app

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/url"
	"strings"
	"unicode/utf8"

	einotool "github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"

	"github.com/mochyai/mochy/internal/kernel"
	"github.com/mochyai/mochy/internal/msg/wire"
	"github.com/mochyai/mochy/internal/tool"
	"github.com/mochyai/mochy/internal/toolrt"
	"github.com/mochyai/mochy/internal/tools/domain"
	"github.com/mochyai/mochy/internal/tools/web"
)

// Names of the web tools.
const (
	ToolWebSearch = domain.ToolWebSearch
	ToolWebFetch  = "WebFetch"
)

const maxFetchBytes = 10 << 20 // 910e189 internal/tools/firecrawl.go:30-33

// NewWebTools returns WebFetch and WebSearch. Both are always registered
// and their definitions are static and name no backend or startup date, so
// every deployment, process and restart sees the same bytes; who serves a
// call is resolved by s per call.
func NewWebTools(s *Web) []toolrt.Tool {
	return []toolrt.Tool{webFetch(s), webSearch(s)}
}

// webTool is a tool whose result is external content: every result it
// returns carries the source web:<exec>, which memory passes along as an
// external source marker, and may carry display metadata.
type webTool struct {
	info   *schema.ToolInfo
	traits tool.Traits
	run    func(ctx context.Context, sc toolrt.Scope, args string) (text string, display json.RawMessage, err error)
}

func (t webTool) Info(context.Context) (*schema.ToolInfo, error) { return t.info, nil }
func (t webTool) Traits() tool.Traits                            { return t.traits }

// InvokableRun runs only with a Scope; without one it does nothing.
func (t webTool) InvokableRun(ctx context.Context, args string, opts ...einotool.Option) (string, error) {
	sc, ok := toolrt.ScopeOf(opts...)
	if !ok {
		return "", errNoScope
	}
	text, _, err := t.run(ctx, sc, args)
	return text, err
}

var _ einotool.InvokableTool = webTool{}

// execute is Catalog.run for a webTool. An error result carries no
// source: its text is ours, not the page's.
func (t webTool) execute(ctx context.Context, sc toolrt.Scope, args string) (toolrt.Outcome, error) {
	text, display, err := t.run(ctx, sc, args)
	if err != nil {
		return settle(ctx, err)
	}
	if err := context.Cause(ctx); err != nil && !stopped(ctx) {
		return toolrt.Outcome{}, err
	}
	o := textOutcome(text)
	o.Display, o.Sources = display, []wire.SourceID{webSource(sc.Exec)}
	return o, nil
}

// webTraits are a web tool's: rerun on takeover, and a slow call goes to
// the background, where it runs on in this process (old
// tools/background.go: WebFetch and WebSearch move after 2 minutes or on
// send-now, never start there).
func webTraits() tool.Traits {
	t := pure(GroupWeb, tool.Yes, tool.Needs{})
	t.Yieldable = tool.Yes
	return t
}

// webSource names the content one call brought in. The exec is derived
// from the call, so a rerun names the same source.
func webSource(exec kernel.ExecID) wire.SourceID { return wire.SourceID("web:" + string(exec)) }

// webSearchDesc includes citation guidance, the saved-output note, and
// the background note.
var webSearchDesc = `- Allows Claude to search the web and use the results to inform responses
- Provides up-to-date information for current events and recent data
- Returns search result information formatted as search result blocks, including links as markdown hyperlinks
- Use this tool for accessing information beyond Claude's knowledge cutoff
- Searches are performed automatically within a single API call

## Citations

Cite sources in the final response using Markdown links:

- Cite a single source as ` + "`[short descriptive source title](https://example.com/page)`" + `.
- Cite multiple sources with separate Markdown links, for example
  ` + "`[first source](https://example.com/one), [second source](https://example.com/two)`" + `.
- Link directly to the page that supports the claim. Do not link to search result
  pages or use bare URLs.

Formatting of citations:

- Place each citation as near as possible to the claim it supports, normally at
  the end of the sentence or paragraph and after punctuation.
- Do not place citations inside code fences.
- Do not put citations on a line by themselves or collect all citations at the
  end of the response.

If you browse the internet, cite statements supported by web sources. Each cited
source must directly support the associated claim. Prefer primary and
authoritative sources, and use sources from different domains when the response
benefits from multiple perspectives.

Usage notes:
  - Domain filtering is supported to include or block specific websites
  - allowed_domains and blocked_domains are mutually exclusive

IMPORTANT - Use the correct year in search queries:
  - Use the current year from the conversation context when searching for recent information, documentation, or current events.
  - Example: If the user asks for "latest React docs", search for "React documentation" with the current year, NOT last year` +
	domain.SpillNote + domain.AutoBackgroundNote

type searchArgs struct {
	Query          string   `json:"query"`
	AllowedDomains []string `json:"allowed_domains"`
	BlockedDomains []string `json:"blocked_domains"`
}

func webSearch(s *Web) toolrt.Tool {
	return webTool{
		info: info(ToolWebSearch, webSearchDesc, map[string]*schema.ParameterInfo{
			"query":           str("The search query to use"),
			"allowed_domains": strs("Only include search results from these domains"),
			"blocked_domains": strs("Never include search results from these domains"),
		}, "query"),
		traits: webTraits(),
		run: func(ctx context.Context, sc toolrt.Scope, args string) (string, json.RawMessage, error) {
			var a searchArgs
			if err := decode(args, &a); err != nil {
				return "", nil, err
			}
			if err := domain.CheckSearch(a.Query, a.AllowedDomains, a.BlockedDomains); err != nil {
				return "", nil, err
			}
			searcher, err := s.searcher(ctx, sc)
			if err != nil {
				return "", nil, err
			}
			hits, err := searcher.Search(ctx, web.SearchQuery{Text: a.Query, Limit: domain.SearchHits,
				AllowedDomains: a.AllowedDomains, BlockedDomains: a.BlockedDomains})
			var we *web.Error
			if errors.As(err, &we) && we.Kind == web.KindUnavailable {
				reason := err.Error()
				if we.Err != nil {
					reason = we.Err.Error()
				}
				return "", nil, &SearchUnavailable{Reason: reason}
			}
			if err != nil {
				return "", nil, err
			}
			out := make([]domain.SearchHit, len(hits))
			for i, h := range hits {
				out[i] = domain.SearchHit{Title: h.Title, URL: h.URL, Snippet: h.Snippet}
			}
			return domain.SearchText(a.Query, out), nil, nil
		},
	}
}

// webFetchDesc is 5c7889d web_fetch.go:31-45 verbatim, with Shell for
// exec_command, the saved-output note and the background note.
var webFetchDesc = `IMPORTANT: WebFetch WILL FAIL for authenticated or private URLs. Before using this tool, check if the URL points to an authenticated service (e.g. Google Docs, Confluence, Jira, GitHub). If so, look for a specialized MCP tool that provides authenticated access.

- Fetches content from a specified URL and converts HTML to clean markdown
- Takes a URL and returns the extracted page content as markdown
- Large results are saved in the sandbox; use Read with offset/limit or Grep on the returned path
- Use this tool when you need to retrieve and analyze web content

Usage notes:
  - IMPORTANT: If an MCP-provided web fetch tool is available, prefer using that tool instead of this one, as it may have fewer restrictions.
  - The URL must be a fully-formed valid URL
  - HTTP URLs will be automatically upgraded to HTTPS
  - Does not modify the website; large results may be saved to a local sandbox file
  - For GitHub URLs, prefer using the gh CLI via ` + domain.ToolShell + ` instead (e.g., gh pr view, gh issue view, gh api).` +
	domain.SpillNote + domain.AutoBackgroundNote

type fetchArgs struct {
	URL string `json:"url"`
}

func webFetch(s *Web) toolrt.Tool {
	return webTool{
		info:   info(ToolWebFetch, webFetchDesc, map[string]*schema.ParameterInfo{"url": str("The URL to fetch content from")}, "url"),
		traits: webTraits(),
		run: func(ctx context.Context, sc toolrt.Scope, args string) (string, json.RawMessage, error) {
			var a fetchArgs
			if err := decode(args, &a); err != nil {
				return "", nil, err
			}
			u, err := domain.FetchURL(a.URL)
			if err != nil {
				return "", nil, err
			}
			f, err := s.fetcher(ctx, sc.Owner)
			if err != nil {
				return "", nil, err
			}
			r, err := f.Fetch(ctx, web.FetchRequest{URL: u, MaxBytes: maxFetchBytes})
			if err != nil {
				return "", nil, err
			}
			return fetchedPage(r)
		},
	}
}

// fetchMeta is the display-only web_fetch metadata of a fetched page: what
// the card shows, never the model (5c7889d toolmeta.WebFetchMeta).
type fetchMeta struct {
	Title   string `json:"title,omitempty"`
	URL     string `json:"url,omitempty"`
	Host    string `json:"host,omitempty"`
	Favicon string `json:"favicon,omitempty"`
}

// fetchedPage is the text of a response, HTML as markdown, and its
// web_fetch metadata: the title and favicon a hosted backend reports, else
// those read from the HTML. Other text passes through and anything else
// is refused. As the old WebFetch (910e189 internal/tools/web_fetch.go:
// 103-140) an error status still gives the body; its code heads the text.
func fetchedPage(r web.FetchResponse) (string, json.RawMessage, error) {
	mt, _, _ := mime.ParseMediaType(r.ContentType)
	meta := fetchMeta{URL: r.FinalURL, Title: r.Title, Favicon: r.Favicon}
	if u, err := url.Parse(r.FinalURL); err == nil {
		meta.Host = u.Hostname()
	}
	body := string(r.Body)
	switch {
	case mt == "text/html" || mt == "application/xhtml+xml":
		p := readHTML(body, r.FinalURL)
		body, meta.Title, meta.Favicon = p.markdown, cmp.Or(meta.Title, p.title), cmp.Or(meta.Favicon, p.favicon)
	case strings.HasPrefix(mt, "text/") || mt == "application/json" || mt == "application/xml" || mt == "":
	default:
		return "", nil, fmt.Errorf("%s is %s, which is not text", r.FinalURL, mt)
	}
	if !utf8.ValidString(body) {
		body = strings.ToValidUTF8(body, "�")
	}
	if r.Truncated {
		body += domain.PageCutMark
	}
	if r.Status >= 400 {
		body = fmt.Sprintf("%s answered HTTP %d.\n\n%s", r.FinalURL, r.Status, body)
	}
	display, err := json.Marshal(map[string]fetchMeta{"web_fetch": meta})
	return body, display, err
}
