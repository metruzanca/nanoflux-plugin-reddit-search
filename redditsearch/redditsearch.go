// Package redditsearch serves nanoflux's reddit reader as an out-of-process
// plugin. Reddit's search and listing pages have no RSS/Atom feed and are
// login-gated, so the plugin reads old.reddit.com's HTML with a logged-in
// session and turns the results into a feed.
//
// The scraping, URL shapes, session handling and media resolution live in the
// github.com/metruzanca/old-reddit-client library. This package is the nanoflux
// adapter: it maps library posts to plugin items, owns the HTML summaries and
// card classification nanoflux renders, and maps library errors to the plugin
// API's error types.
package redditsearch

import (
	"context"
	_ "embed"
	"errors"
	"net/url"
	"strings"
	"sync"
	"time"

	oldreddit "github.com/metruzanca/old-reddit-client"

	"github.com/metruzanca/nanoflux/pluginapi"
)

// Name is the plugin's stable identifier (stored in feeds.plugin_name).
const Name = "reddit-search"

// readme is the plugin's Markdown documentation, shown in the app's docs modal.
//
//go:embed readme.md
var readme string

// userAgent is a desktop Firefox identity. Reddit rejects a default or empty
// User-Agent, so the host sends this for every mediated request.
const userAgent = oldreddit.DefaultUserAgent

// notConfigured is the message shown when the plugin has no usable account.
const notConfigured = "reddit is not configured: set a reddit_session cookie, or a username and password, in the admin plugins page"

// Plugin is the reddit search Fetcher. It holds the configured account and a
// cached logged-in library client; nanoflux keeps one instance alive for the
// life of the subprocess.
type Plugin struct {
	mu              sync.Mutex
	cfg             Config
	client          *oldreddit.Client
	account         string // reddit account the configured session belongs to
	accountFetching bool   // an account lookup is in flight
}

var (
	_ pluginapi.Fetcher      = (*Plugin)(nil)
	_ pluginapi.Renderer     = (*Plugin)(nil)
	_ pluginapi.SharedKeyer  = (*Plugin)(nil)
	_ pluginapi.Categorizer  = (*Plugin)(nil)
	_ pluginapi.URLPolicy    = (*Plugin)(nil)
	_ pluginapi.Decoration   = (*Plugin)(nil)
	_ pluginapi.Docser       = (*Plugin)(nil)
	_ pluginapi.Configurable = (*Plugin)(nil)
)

// Meta declares the plugin and its browser User-Agent. RawNetwork is set because
// a username/password login needs its own cookie-handling HTTP client; the
// search fetches themselves still go through the host so its rate-limit pacing
// applies.
func (*Plugin) Meta() pluginapi.Meta {
	return pluginapi.Meta{
		Name:       Name,
		APIVersion: pluginapi.APIVersion,
		UserAgent:  userAgent,
		RawNetwork: true,
		Summary:    "reddit: reads subreddits, users, and searches with your own logged-in session",
		// Reddit's HTML pages share one tight request budget per account and
		// host. The host uses the larger of this and its configured minimum.
		MinPollInterval: time.Hour,
	}
}

// Docs returns this plugin's Markdown documentation.
func (*Plugin) Docs() string { return readme }

// Match handles fetch, URL rules, discovery and the reddit view-time
// capabilities for reddit search, subreddit and user URLs.
func (*Plugin) Match(u *url.URL, cap pluginapi.Capability) bool {
	if u == nil {
		return false
	}
	if cap == pluginapi.CapBypassProxy {
		return oldreddit.IsRedditMediaHost(u.Hostname())
	}
	if !oldreddit.IsRedditHost(u.Hostname()) {
		return false
	}
	switch cap {
	case pluginapi.CapRender, pluginapi.CapDocs, pluginapi.CapSharedKey, pluginapi.CapCategorize,
		pluginapi.CapDecorate, pluginapi.CapMinPollInterval:
		return true
	case pluginapi.CapDiscover, pluginapi.CapURLPolicy:
		if oldreddit.CanonicalSearchURL(u.String()) != "" {
			return true
		}
		_, ok := oldreddit.ListingTarget(u.String())
		return ok
	case pluginapi.CapFetch:
		if oldreddit.CanonicalSearchURL(u.String()) != "" {
			return true
		}
		_, ok := oldreddit.ListingTarget(u.String())
		return ok
	default:
		return false
	}
}

// Discover offers a derived feed for a reddit search, subreddit or user page.
// The candidate is Derived: the feed URL follows from the page URL alone, so
// the host never fetches the page to validate it.
func (*Plugin) Discover(_ context.Context, pageURL string, _ pluginapi.Host) ([]pluginapi.Candidate, error) {
	if canonical := oldreddit.CanonicalSearchURL(pageURL); canonical != "" {
		return []pluginapi.Candidate{{
			FeedURL: canonical,
			Title:   searchTitle(canonical),
			HomeURL: canonical,
			Derived: true,
		}}, nil
	}
	target, ok := oldreddit.ListingTarget(pageURL)
	if !ok {
		return nil, pluginapi.ErrUnsupportedCapability
	}
	author := target.Name
	if target.Kind == "r" {
		author = "r/" + target.Name
	}
	return []pluginapi.Candidate{{
		FeedURL:    target.URL,
		Title:      target.DisplayName(),
		HomeURL:    target.HomeURL(),
		AuthorName: author,
		Derived:    true,
	}}, nil
}

// CanonicalizeFeedURL normalizes a search URL to the shape the plugin fetches:
// the old.reddit.com host, sort=new and t=all, and a /r/{sub}/search path
// folded into a subreddit: query term. A subreddit or user posts URL is
// normalized to its /new listing. It is idempotent and returns other URLs
// unchanged.
func (*Plugin) CanonicalizeFeedURL(raw string) string {
	return oldreddit.CanonicalizeFeedURL(raw)
}

// FeedToken returns the "r/<sub>" or "u/<name>" token a reddit feed URL
// represents, so the host can match an item's categories back to a subscribed
// feed. A search feed has no token.
func (*Plugin) FeedToken(feedURL string) string {
	return oldreddit.TargetToken(feedURL)
}

// Fetch dispatches on the URL shape: a search page is scraped from the search
// results, and a subreddit/user posts feed from its /new listing.
func (p *Plugin) Fetch(ctx context.Context, req pluginapi.FetchRequest, h pluginapi.Host) (pluginapi.Result, error) {
	if canonical := oldreddit.CanonicalSearchURL(req.URL); canonical != "" {
		return p.fetchSearch(ctx, canonical, h)
	}
	target, ok := oldreddit.ListingTarget(req.URL)
	if !ok {
		return pluginapi.Result{}, errors.New("not a reddit search or feed URL")
	}
	return p.fetchListing(ctx, target, h)
}

// fetchSearch scrapes one page of search results into feed items, newest first.
// It returns the next-page URL for "load older" when reddit offers one.
func (p *Plugin) fetchSearch(ctx context.Context, canonical string, h pluginapi.Host) (pluginapi.Result, error) {
	if !p.loadConfig().Complete() {
		return pluginapi.Result{}, errors.New(notConfigured)
	}
	res, err := p.oldClient().Search(withHost(ctx, h), canonical)
	if err != nil {
		return pluginapi.Result{}, mapFetchError(err, true)
	}
	if len(res.Posts) == 0 {
		return pluginapi.Result{}, errors.New("no results found for reddit search")
	}
	return pluginapi.Result{
		Feed: pluginapi.Feed{
			Title:   searchTitle(canonical),
			HomeURL: canonical,
		},
		Items:       p.items(res.Posts, true),
		NextPageURL: res.NextPageURL,
	}, nil
}

// fetchListing scrapes a subreddit or user posts listing. There is no .rss
// fallback: the listing is the only fetch path, so a missing or expired session
// is an error the feed card surfaces until the operator fixes it.
func (p *Plugin) fetchListing(ctx context.Context, target oldreddit.Target, h pluginapi.Host) (pluginapi.Result, error) {
	if !p.loadConfig().Complete() {
		return pluginapi.Result{}, errors.New(notConfigured)
	}
	res, err := p.oldClient().FetchListing(withHost(ctx, h), target)
	if err != nil {
		return pluginapi.Result{}, mapFetchError(err, false)
	}
	if len(res.Posts) == 0 {
		h.Logf("reddit listing %s parsed no posts", target.URL)
	}
	return pluginapi.Result{
		Feed:        pluginapi.Feed{Title: target.DisplayName(), HomeURL: target.HomeURL()},
		Items:       p.items(res.Posts, false),
		NextPageURL: res.NextPageURL,
	}, nil
}

// oldClient returns the shared library client, creating it on first use.
func (p *Plugin) oldClient() *oldreddit.Client {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.client == nil {
		p.client = oldreddit.New(oldreddit.Config{Transport: hostTransport{}})
	}
	return p.client
}

// loadConfig returns the configured account.
func (p *Plugin) loadConfig() Config {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.cfg
}

// searchTitle renders a feed title from a canonical search URL's query.
func searchTitle(canonical string) string {
	if q := oldreddit.SearchQuery(canonical); q != "" {
		return "search: " + q
	}
	return "search"
}

// hostTimeFormat is the plugin API's published-at format.
const hostTimeFormat = "2006-01-02 15:04:05"

// formatTime renders a library post time in the host's format.
func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(hostTimeFormat)
}

// nonEmpty returns the first non-blank value.
func nonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
