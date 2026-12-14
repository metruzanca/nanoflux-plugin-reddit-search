package redditsearch

import (
	"context"
	"errors"
	"html"
	"net/http"
	"strings"
	"time"

	oldreddit "github.com/metruzanca/old-reddit-client"

	"github.com/metruzanca/nanoflux/pluginapi"
)

// --- host transport ---

// hostKey carries the pluginapi.Host through a context so the library client
// can stay a single long-lived instance (keeping its session and gallery
// caches) while still routing every request through the host nanoflux passed to
// the current call.
type hostKey struct{}

func withHost(ctx context.Context, h pluginapi.Host) context.Context {
	return context.WithValue(ctx, hostKey{}, h)
}

func hostFromContext(ctx context.Context) pluginapi.Host {
	h, _ := ctx.Value(hostKey{}).(pluginapi.Host)
	return h
}

// hostTransport adapts pluginapi.Host to the library's Transport.
type hostTransport struct{}

func (hostTransport) Do(ctx context.Context, req oldreddit.Request) (oldreddit.Response, error) {
	h := hostFromContext(ctx)
	if h == nil {
		return oldreddit.Response{}, errors.New("reddit: no host in context")
	}
	headers := make(map[string]string, len(req.Header))
	for k, values := range req.Header {
		if len(values) > 0 {
			headers[k] = values[0]
		}
	}
	resp, err := h.Do(ctx, pluginapi.HTTPRequest{
		Method:  req.Method,
		URL:     req.URL,
		Headers: headers,
		Body:    req.Body,
	})
	if err != nil {
		return oldreddit.Response{}, err
	}
	if resp.RateLimited {
		return oldreddit.Response{}, &rateLimitError{URL: req.URL, Status: resp.Status, RetryAfter: resp.RetryAfter}
	}
	return oldreddit.Response{
		Status: resp.Status,
		Header: headerFromMap(resp.Headers),
		Body:   resp.Body,
	}, nil
}

// rateLimitError is the plugin's marker for a rate-limited host response. The
// library passes transport errors through untouched, so this survives to
// mapFetchError.
type rateLimitError struct {
	URL        string
	Status     int
	RetryAfter time.Duration
}

func (e *rateLimitError) Error() string { return "reddit: rate limited" }

func headerFromMap(in map[string]string) http.Header {
	out := make(http.Header, len(in))
	for k, v := range in {
		out.Set(k, v)
	}
	return out
}

// --- error mapping ---

// mapFetchError turns the library's errors into the plugin API's. search selects
// the login-wall message the search and listing paths have always used, which
// differ.
func mapFetchError(err error, search bool) error {
	if err == nil {
		return nil
	}
	var rl *rateLimitError
	if errors.As(err, &rl) {
		return &pluginapi.RateLimit{URL: rl.URL, Status: rl.Status, RetryAfter: rl.RetryAfter}
	}
	var gone *oldreddit.GoneError
	if errors.As(err, &gone) {
		return &pluginapi.PermanentError{
			Code:   gone.StatusCode,
			Reason: "reddit " + gone.Kind + " was " + gone.State,
		}
	}
	var he *oldreddit.HTTPError
	if errors.As(err, &he) {
		return &pluginapi.StatusError{Code: he.StatusCode, URL: he.URL}
	}
	if errors.Is(err, oldreddit.ErrLoginRequired) {
		if search {
			return errors.New("reddit returned a login page: the session is missing or expired")
		}
		return errors.New("reddit returned a login or block page: the session is missing or expired")
	}
	if errors.Is(err, oldreddit.ErrNotConfigured) {
		return errors.New(notConfigured)
	}
	return err
}

// --- post mapping ---

// items maps library posts to plugin items. search selects the search result
// shape: its destination comes from the result footer and reddit-hosted
// destinations are not turned into a summary. A listing post carries its self
// body and a "[link]" marker instead.
func (p *Plugin) items(posts []oldreddit.Post, search bool) []pluginapi.Item {
	out := make([]pluginapi.Item, 0, len(posts))
	for _, post := range posts {
		it := pluginapi.Item{
			GUID:        post.Fullname,
			Identity:    post.Fullname,
			Title:       nonEmpty(post.Title, "Post "+post.ID),
			Link:        post.Permalink,
			PublishedAt: formatTime(post.PublishedAt),
		}
		if post.Subreddit != "" {
			it.Categories = append(it.Categories, "r/"+post.Subreddit)
		}
		if post.Author != "" {
			it.Categories = append(it.Categories, "u/"+post.Author)
		}
		// Reddit calls self posts text posts. Tag them as such at ingest even
		// when the body is short, because the site's post type is authoritative.
		// post.Kind also catches search results, whose parser does not set
		// IsSelf.
		if post.IsSelf || post.Kind() == oldreddit.KindText {
			it.Categories = append(it.Categories, pluginapi.CategoryTypeText)
		}

		dest := post.Destination
		if search {
			switch {
			case oldreddit.IsImageDestination(dest):
				it.ImageURL = dest
				it.Summary = imageSummary(dest)
			case dest != "" && !oldreddit.IsRedditHost(oldreddit.HostOf(dest)):
				it.Summary = linkSummary(dest)
			}
		} else {
			if oldreddit.IsImageDestination(dest) {
				it.ImageURL = dest
				it.Summary = imageSummary(dest)
			} else {
				// A non-self post can carry reddit's preview thumbnail for its
				// destination. Keep it as the row image so a link, gallery or
				// video card shows a preview without opening the item.
				if !post.IsSelf && dest != "" && dest != it.Link {
					it.ImageURL = post.PreviewImage
				}
				var parts []string
				if post.BodyHTML != "" {
					parts = append(parts, post.BodyHTML)
				}
				if dest != "" {
					parts = append(parts, listingLinkSummary(dest))
				}
				it.Summary = strings.Join(parts, "\n")
			}
		}
		out = append(out, it)
	}
	return out
}

// imageSummary renders an image as the item body so the host classifies the post
// as an image (single <img>, no text) and the modal shows it.
func imageSummary(img string) string {
	e := html.EscapeString(img)
	return `<a href="` + e + `"><img src="` + e + `" alt=""></a>`
}

// linkSummary renders a link post's destination as its body.
func linkSummary(dest string) string {
	e := html.EscapeString(dest)
	return `<p><a href="` + e + `" class="external">` + e + `</a></p>`
}

// listingLinkSummary renders a listing post's destination with reddit's "[link]"
// marker.
func listingLinkSummary(dest string) string {
	e := html.EscapeString(dest)
	return `<p><a href="` + e + `">[link]</a></p>`
}
