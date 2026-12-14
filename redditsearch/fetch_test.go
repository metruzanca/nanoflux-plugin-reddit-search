package redditsearch

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	oldreddit "github.com/metruzanca/old-reddit-client"

	"github.com/metruzanca/nanoflux/pluginapi"
)

// fakeHost is an in-process pluginapi.Host for tests.
type fakeHost struct {
	do      func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error)
	lastReq pluginapi.HTTPRequest
}

func (h *fakeHost) Do(_ context.Context, req pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
	h.lastReq = req
	if h.do != nil {
		return h.do(context.Background(), req)
	}
	return pluginapi.HTTPResponse{Status: http.StatusOK}, nil
}
func (h *fakeHost) Now() time.Time      { return time.Unix(0, 0).UTC() }
func (h *fakeHost) Logf(string, ...any) {}

// searchFixture mirrors old.reddit.com's search result markup: the post
// identity is data-fullname only, and title/link/author/subreddit/time/
// destination live in anchors and a <time> element.
const searchFixture = `<!doctype html><html><body>
<div class=" search-result search-result-link has-thumbnail has-linkflair " data-fullname="t3_abc123">
  <a href="/r/golang/comments/abc123/some_title/" class="may-blank thumbnail "><img src="//preview.redd.it/abc123.jpeg?width=140&amp;height=140&amp;crop=1:1,smart&amp;auto=webp&amp;s=sig" width="70" height="70" alt=""></a>
  <div>
    <header class="search-result-header"><a href="https://old.reddit.com/r/golang/comments/abc123/some_title/" class="search-title may-blank">Some &amp; Title</a></header>
    <div class="search-result-meta"><span class="search-time">submitted <time title="x" datetime="2023-11-14T22:13:20+00:00">then</time></span> <span class="search-author">by <a href="https://old.reddit.com/user/example-poster" class="author may-blank id-t2_x">example-poster</a><span class="userattrs"></span></span> <span>to <a href="https://www.reddit.com/r/golang/" class="search-subreddit-link may-blank"><span>r/<span class="highlightwords">golang</span></span></a></span></div>
    <div class="search-result-footer"><span class="search-result-icon search-result-icon-external"></span><a href="https://i.redd.it/abc123.jpeg" class="search-link may-blank">https://i.redd.it/abc123.jpeg</a></div>
  </div>
</div>
<div class=" search-result search-result-link " data-fullname="t3_def456">
  <a href="/r/rust/comments/def456/other/" class="may-blank thumbnail "><img src="//preview.redd.it/def456.jpg?s=x" width="70" height="70" alt=""></a>
  <div>
    <header class="search-result-header"><a href="https://www.reddit.com/r/rust/comments/def456/other/" class="search-title may-blank">Other</a></header>
    <div class="search-result-meta"><span class="search-time">submitted <time datetime="2023-11-14T22:15:00+00:00">then</time></span> <span class="search-author">by <a href="/user/someoneelse" class="author">someoneelse</a></span> <span>to <a href="/r/rust/" class="search-subreddit-link">r/rust</a></span></div>
    <div class="search-result-footer"><span class="search-result-icon"></span><a href="https://example.com/article" class="search-link may-blank">https://example.com/article</a></div>
  </div>
</div>
<span class="next-button"><a href="https://old.reddit.com/search?q=foo&amp;sort=new&amp;t=all&amp;after=t3_def456&amp;count=25" rel="nofollow next">next</a></span>
</body></html>`

// listingFixture mirrors old.reddit.com's /new listing markup.
const listingFixture = `<!doctype html><html><body>
<div class=" thing id-t3_abc123 odd link " data-fullname="t3_abc123" data-type="link" data-author="alice" data-subreddit="golang" data-permalink="/r/golang/comments/abc123/some_title/" data-url="https://example.com/article" data-timestamp="1700000000">
  <a class="thumbnail may-blank" href="https://example.com/article"><img src="//external-preview.redd.it/example123.jpeg?width=140&amp;height=140&amp;crop=1:1,smart&amp;auto=webp&amp;s=sig" width="70" height="70" alt=""></a>
  <div class="entry unvoted">
    <div class="top-matter">
      <p class="title"><a class="title may-blank" href="https://example.com/article">Some &amp; Title</a> <span class="domain">(<span>example.com</span>)</span></p>
      <p class="tagline">submitted <time datetime="2023-11-14T22:13:20+00:00">then</time> by <a class="author" href="/user/alice">alice</a> to <a class="subreddit" href="/r/golang/">r/golang</a></p>
    </div>
  </div>
</div>
<div class=" thing id-t3_self1 even link self" data-fullname="t3_self1" data-type="self" data-author="bob" data-subreddit="lounge" data-permalink="/r/lounge/comments/self1/hello/" data-url="https://www.reddit.com/r/lounge/comments/self1/hello/" data-timestamp="1700000001000">
  <div class="entry">
    <p class="title"><a class="title" href="https://www.reddit.com/r/lounge/comments/self1/hello/">Hello</a></p>
    <div class="expando"><div class="usertext-body may-blank-within md-container"><div class="md"><p>Self text</p></div></div></div>
  </div>
</div>
<div class=" thing id-t3_img1 odd link" data-fullname="t3_img1" data-author="carol" data-subreddit="pics" data-permalink="/r/pics/comments/img1/pic/" data-url="https://i.redd.it/img1.jpeg" data-timestamp="1700000002000">
  <div class="entry"><p class="title"><a class="title" href="https://i.redd.it/img1.jpeg">Pic</a></p></div>
</div>
<span class="next-button"><a href="/r/golang/new/?count=25&amp;after=t3_abc123">next</a></span>
</body></html>`

func mustURL(t *testing.T, raw string) *url.URL {
	t.Helper()
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatalf("parse %q: %v", raw, err)
	}
	return u
}

func TestMatch(t *testing.T) {
	p := &Plugin{}
	must := func(raw string) *url.URL { return mustURL(t, raw) }
	if !p.Match(must("https://old.reddit.com/search?q=x"), pluginapi.CapFetch) {
		t.Error("search URL should match fetch")
	}
	if !p.Match(must("https://old.reddit.com/r/golang/search"), pluginapi.CapDiscover) {
		t.Error("subreddit search URL should match discover")
	}
	if !p.Match(must("https://old.reddit.com/search?q=x"), pluginapi.CapMinPollInterval) {
		t.Error("search URL should claim the poll floor")
	}
	if !p.Match(must("https://old.reddit.com/r/golang"), pluginapi.CapMinPollInterval) {
		t.Error("a subreddit feed should claim the poll floor")
	}
	if got := p.Meta().MinPollInterval; got != time.Hour {
		t.Errorf("MinPollInterval = %v, want 1h", got)
	}
	if !p.Match(must("https://old.reddit.com/r/golang"), pluginapi.CapFetch) {
		t.Error("a subreddit feed should match fetch")
	}
	if p.Match(must("https://example.com/search"), pluginapi.CapFetch) {
		t.Error("non-reddit host should not match")
	}
}

func TestDiscover(t *testing.T) {
	p := &Plugin{}
	cs, err := p.Discover(context.Background(), "https://old.reddit.com/r/golang/search?q=generics", &fakeHost{})
	if err != nil || len(cs) != 1 {
		t.Fatalf("Discover = %v, %v", cs, err)
	}
	c := cs[0]
	if !c.Derived {
		t.Error("candidate should be Derived")
	}
	if c.FeedURL != "https://old.reddit.com/search?q=subreddit%3Agolang+generics&sort=new&t=all" {
		t.Errorf("FeedURL = %q", c.FeedURL)
	}
	if c.Title != "search: subreddit:golang generics" {
		t.Errorf("Title = %q", c.Title)
	}
	if _, err := p.Discover(context.Background(), "https://example.com/", &fakeHost{}); !errors.Is(err, pluginapi.ErrUnsupportedCapability) {
		t.Errorf("non-search Discover err = %v", err)
	}
}

func TestFetchSearch(t *testing.T) {
	p := &Plugin{}
	p.Configure(map[string]string{"session": "abc", "include_nsfw": "1"})
	h := &fakeHost{do: func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{Status: http.StatusOK, Body: []byte(searchFixture)}, nil
	}}
	res, err := p.Fetch(context.Background(), pluginapi.FetchRequest{
		URL: "https://old.reddit.com/r/golang/search?q=generics",
	}, h)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(res.Items) != 2 {
		t.Fatalf("items = %d", len(res.Items))
	}
	first := res.Items[0]
	if first.GUID != "t3_abc123" || first.Identity != "t3_abc123" {
		t.Errorf("identity = %q/%q", first.GUID, first.Identity)
	}
	if first.Title != "Some & Title" {
		t.Errorf("Title = %q", first.Title)
	}
	if first.Link != "https://www.reddit.com/r/golang/comments/abc123/some_title/" {
		t.Errorf("Link = %q", first.Link)
	}
	if first.ImageURL != "https://i.redd.it/abc123.jpeg" {
		t.Errorf("ImageURL = %q", first.ImageURL)
	}
	if !strings.Contains(first.Summary, `<img src="https://i.redd.it/abc123.jpeg"`) {
		t.Errorf("image post summary should embed the image: %q", first.Summary)
	}
	if len(first.Categories) != 2 || first.Categories[0] != "r/golang" || first.Categories[1] != "u/example-poster" {
		t.Errorf("Categories = %v", first.Categories)
	}
	if first.PublishedAt != "2023-11-14 22:13:20" {
		t.Errorf("PublishedAt = %q", first.PublishedAt)
	}

	second := res.Items[1]
	if second.ImageURL != "" {
		t.Errorf("a link post should have no image, got %q", second.ImageURL)
	}
	if !strings.Contains(second.Summary, `href="https://example.com/article"`) {
		t.Errorf("link post summary should carry the destination: %q", second.Summary)
	}
	if res.Feed.Title != "search: subreddit:golang generics" {
		t.Errorf("Feed.Title = %q", res.Feed.Title)
	}
	if res.Feed.HomeURL != "https://old.reddit.com/search?q=subreddit%3Agolang+generics&sort=new&t=all" {
		t.Errorf("Feed.HomeURL = %q", res.Feed.HomeURL)
	}
	if res.NextPageURL == "" {
		t.Error("expected a next page URL")
	}
	if !strings.Contains(h.lastReq.URL, "include_over_18=on") {
		t.Errorf("NSFW toggle not applied: %q", h.lastReq.URL)
	}
	if h.lastReq.Headers["Cookie"] != "reddit_session=abc" {
		t.Errorf("Cookie = %q", h.lastReq.Headers["Cookie"])
	}
	if !strings.Contains(h.lastReq.URL, "q=subreddit%3Agolang+generics") {
		t.Errorf("fetch URL not canonical: %q", h.lastReq.URL)
	}
}

func TestFetchSearchNoResults(t *testing.T) {
	p := &Plugin{}
	p.Configure(map[string]string{"session": "abc"})
	h := &fakeHost{do: func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{Status: http.StatusOK, Body: []byte(`<html><div id="siteTable"></div></html>`)}, nil
	}}
	_, err := p.Fetch(context.Background(), pluginapi.FetchRequest{URL: "https://old.reddit.com/search?q=x"}, h)
	if err == nil || !strings.Contains(err.Error(), "no results found for reddit search") {
		t.Fatalf("err = %v, want a no-results error", err)
	}
}

func TestFetchListing(t *testing.T) {
	p := &Plugin{}
	p.Configure(map[string]string{"session": "abc", "include_nsfw": "1"})
	h := &fakeHost{do: func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{Status: http.StatusOK, Body: []byte(listingFixture)}, nil
	}}
	res, err := p.Fetch(context.Background(), pluginapi.FetchRequest{URL: "https://www.reddit.com/r/golang/.rss"}, h)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(res.Items) != 3 {
		t.Fatalf("items = %d", len(res.Items))
	}
	if res.Feed.Title != "r/golang" || res.Feed.HomeURL != "https://www.reddit.com/r/golang" {
		t.Errorf("feed = %+v", res.Feed)
	}
	if !strings.Contains(h.lastReq.URL, "old.reddit.com/r/golang/new/") {
		t.Errorf("listing URL = %q", h.lastReq.URL)
	}
	if !strings.Contains(h.lastReq.Headers["Cookie"], "reddit_session=abc") || !strings.Contains(h.lastReq.Headers["Cookie"], "over18=1") {
		t.Errorf("Cookie = %q", h.lastReq.Headers["Cookie"])
	}
	if res.NextPageURL == "" {
		t.Error("expected next page URL")
	}

	first := res.Items[0]
	if first.ImageURL != "https://external-preview.redd.it/example123.jpeg?width=140&height=140&crop=1:1,smart&auto=webp&s=sig" {
		t.Errorf("link ImageURL = %q", first.ImageURL)
	}
	if !strings.Contains(first.Summary, `href="https://example.com/article"`) || !strings.Contains(first.Summary, "[link]") {
		t.Errorf("link summary = %q", first.Summary)
	}
	if first.PublishedAt != "2023-11-14 22:13:20" {
		t.Errorf("PublishedAt = %q", first.PublishedAt)
	}

	self := res.Items[1]
	if !strings.Contains(self.Summary, "Self text") || !strings.Contains(self.Summary, "[link]") {
		t.Errorf("self summary = %q", self.Summary)
	}
	if self.ImageURL != "" {
		t.Errorf("self should not use a listing thumbnail: %q", self.ImageURL)
	}
	if len(self.Categories) != 3 || self.Categories[0] != "r/lounge" || self.Categories[1] != "u/bob" || self.Categories[2] != pluginapi.CategoryTypeText {
		t.Errorf("self Categories = %v, want subreddit, author and %s", self.Categories, pluginapi.CategoryTypeText)
	}
	if len(first.Categories) != 2 {
		t.Errorf("link post should not be tagged as text: %v", first.Categories)
	}

	img := res.Items[2]
	if img.ImageURL != "https://i.redd.it/img1.jpeg" {
		t.Errorf("ImageURL = %q", img.ImageURL)
	}
	if !strings.Contains(img.Summary, `<img src="https://i.redd.it/img1.jpeg"`) {
		t.Errorf("image summary = %q", img.Summary)
	}
}

func TestSearchTextPostTagged(t *testing.T) {
	p := &Plugin{}
	// The library's search parser does not set IsSelf, so a self post is
	// recognized by its reddit permalink destination.
	got := p.items([]oldreddit.Post{
		{Fullname: "t3_self", Destination: "https://www.reddit.com/r/lounge/comments/self/hello/"},
		{Fullname: "t3_link", Destination: "https://example.com/article"},
	}, true)
	if len(got) != 2 {
		t.Fatalf("items = %d", len(got))
	}
	if len(got[0].Categories) != 1 || got[0].Categories[0] != pluginapi.CategoryTypeText {
		t.Errorf("self search item Categories = %v, want [%s]", got[0].Categories, pluginapi.CategoryTypeText)
	}
	if len(got[1].Categories) != 0 {
		t.Errorf("link search item should not be tagged as text: %v", got[1].Categories)
	}
}

func TestFetchUnconfigured(t *testing.T) {
	p := &Plugin{}
	calls := 0
	h := &fakeHost{do: func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		calls++
		return pluginapi.HTTPResponse{Status: http.StatusOK}, nil
	}}
	_, err := p.Fetch(context.Background(), pluginapi.FetchRequest{URL: "https://www.reddit.com/r/golang/.rss"}, h)
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("err = %v, want a configuration error", err)
	}
	if calls != 0 {
		t.Fatalf("calls = %d, want 0", calls)
	}

	_, err = p.Fetch(context.Background(), pluginapi.FetchRequest{URL: "https://old.reddit.com/search?q=x"}, &fakeHost{})
	if err == nil || !strings.Contains(err.Error(), "not configured") {
		t.Fatalf("search err = %v, want a configuration error", err)
	}
}

func TestFetchRateLimited(t *testing.T) {
	p := &Plugin{}
	p.Configure(map[string]string{"session": "abc"})
	h := &fakeHost{do: func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{Status: http.StatusTooManyRequests, RateLimited: true, RetryAfter: time.Minute}, nil
	}}
	_, err := p.Fetch(context.Background(), pluginapi.FetchRequest{URL: "https://old.reddit.com/search?q=x"}, h)
	var rl *pluginapi.RateLimit
	if !errors.As(err, &rl) {
		t.Fatalf("err = %v, want *RateLimit", err)
	}
	if rl.RetryAfter != time.Minute {
		t.Fatalf("rate limit = %+v", rl)
	}
}

func TestFetchLoginWall(t *testing.T) {
	p := &Plugin{}
	p.Configure(map[string]string{"session": "expired"})
	h := &fakeHost{do: func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{Status: http.StatusOK, Body: []byte(`<html><div id="login-form">login</div></html>`)}, nil
	}}
	_, err := p.Fetch(context.Background(), pluginapi.FetchRequest{URL: "https://old.reddit.com/search?q=x"}, h)
	if err == nil || !strings.Contains(err.Error(), "reddit returned a login page") {
		t.Fatalf("search err = %v, want a login-wall error", err)
	}

	_, err = p.Fetch(context.Background(), pluginapi.FetchRequest{URL: "https://www.reddit.com/r/golang/.rss"}, h)
	if err == nil || !strings.Contains(err.Error(), "login or block page") {
		t.Fatalf("listing err = %v, want a login-wall error", err)
	}
}

func TestFetchBannedCommunity(t *testing.T) {
	p := &Plugin{}
	p.Configure(map[string]string{"session": "abc"})
	h := &fakeHost{do: func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{Status: http.StatusNotFound, Body: []byte(`<html><head><title>examplecommunity: banned</title></head><body>This community has been banned</body></html>`)}, nil
	}}
	_, err := p.Fetch(context.Background(), pluginapi.FetchRequest{URL: "https://www.reddit.com/r/examplecommunity/.rss"}, h)
	var pe *pluginapi.PermanentError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v, want *PermanentError", err)
	}
	if pe.Reason != "reddit community was banned" || pe.Code != 404 {
		t.Fatalf("permanent = %+v", pe)
	}
}

func TestFetchGenericNotFoundIsTransient(t *testing.T) {
	p := &Plugin{}
	p.Configure(map[string]string{"session": "abc"})
	h := &fakeHost{do: func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{Status: http.StatusNotFound, Body: []byte(`<html><head><title>reddit.com: page not found</title></head></html>`)}, nil
	}}
	_, err := p.Fetch(context.Background(), pluginapi.FetchRequest{URL: "https://www.reddit.com/user/typo/submitted.rss"}, h)
	var se *pluginapi.StatusError
	if !errors.As(err, &se) {
		t.Fatalf("err = %v, want *StatusError", err)
	}
	var pe *pluginapi.PermanentError
	if errors.As(err, &pe) {
		t.Fatalf("generic 404 should not be permanent: %+v", pe)
	}
}

func TestFetchEmptyListing(t *testing.T) {
	p := &Plugin{}
	p.Configure(map[string]string{"session": "abc"})
	h := &fakeHost{do: func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{Status: http.StatusOK, Body: []byte(`<html><div id="siteTable"></div></html>`)}, nil
	}}
	// fakeHost.Logf is a no-op; the assertion is that Fetch succeeds with no
	// posts rather than erroring.
	res, err := p.Fetch(context.Background(), pluginapi.FetchRequest{URL: "https://www.reddit.com/r/golang/.rss"}, h)
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(res.Items) != 0 {
		t.Fatalf("items = %d", len(res.Items))
	}
}

func TestRenderGalleryUsesLibrary(t *testing.T) {
	old := oldreddit.EmbedBaseURL
	oldreddit.EmbedBaseURL = "https://embed.test"
	t.Cleanup(func() { oldreddit.EmbedBaseURL = old })

	h := &fakeHost{do: func(context.Context, pluginapi.HTTPRequest) (pluginapi.HTTPResponse, error) {
		return pluginapi.HTTPResponse{Status: http.StatusOK, Body: []byte(`<img src="https://preview.redd.it/abc123def.jpg?width=1080">`)}, nil
	}}
	p := &Plugin{}
	m, err := p.Render(context.Background(), pluginapi.RenderRequest{
		Link:    "https://www.reddit.com/r/pics/comments/1a/pic/",
		Summary: `<a href="https://www.reddit.com/gallery/abc">[link]</a>`,
	}, h)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}
	if len(m.Gallery) != 1 || m.Gallery[0] != "https://i.redd.it/abc123def.jpg" {
		t.Fatalf("media = %+v", m)
	}
}
