package redditsearch

import (
	"context"
	"net/url"
	"strings"

	xhtml "golang.org/x/net/html"

	oldreddit "github.com/metruzanca/old-reddit-client"

	"github.com/metruzanca/nanoflux/pluginapi"
)

// Render resolves a reddit post's view-time media: an embeddable player for a
// link post, the full-res images of a gallery, or an image post's original. The
// library owns the gallery and oEmbed work; this method only finds the post's
// destination in the item fields nanoflux stored.
func (p *Plugin) Render(ctx context.Context, req pluginapi.RenderRequest, h pluginapi.Host) (pluginapi.Media, error) {
	dest, ok := destination(req)
	if !ok {
		return pluginapi.Media{}, nil
	}
	m := p.oldClient().Media(withHost(ctx, h), oldreddit.MediaRequest{
		Link:        req.Link,
		Destination: dest,
	})
	return pluginapi.Media{
		SourceURL: m.ExternalURL,
		EmbedSrc:  m.EmbedURL,
		Gallery:   m.Images,
	}, nil
}

// destination finds a post's real content URL. A reddit "[link]" anchor is
// preferred; search results and other feed shapes use the summary's first
// anchor instead, and an image post falls back to its stored image. It performs
// no network I/O.
func destination(req pluginapi.RenderRequest) (string, bool) {
	if u, ok := extractLinkAnchor(req.Summary); ok {
		return u, true
	}
	if u, ok := firstSummaryLink(req.Summary); ok {
		return u, true
	}
	if req.ImageURL != "" && oldreddit.IsImagePathURL(req.ImageURL) {
		return req.ImageURL, true
	}
	return "", false
}

// extractLinkAnchor finds the anchor whose text is exactly "[link]", reddit's
// marker for a post's destination, and returns its href.
func extractLinkAnchor(htmlContent string) (string, bool) {
	if htmlContent == "" {
		return "", false
	}
	doc, err := xhtml.Parse(strings.NewReader(htmlContent))
	if err != nil {
		return "", false
	}
	var find func(*xhtml.Node) (string, bool)
	find = func(n *xhtml.Node) (string, bool) {
		if n.Type == xhtml.ElementNode && n.Data == "a" && strings.TrimSpace(nodeText(n)) == "[link]" {
			for _, a := range n.Attr {
				if strings.ToLower(a.Key) != "href" {
					continue
				}
				u, err := url.Parse(a.Val)
				if err == nil && (u.Scheme == "http" || u.Scheme == "https") {
					return u.String(), true
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if u, ok := find(c); ok {
				return u, true
			}
		}
		return "", false
	}
	return find(doc)
}

// firstSummaryLink returns the first http(s) anchor href in a summary. It is
// the fallback for feed items whose summary carries a plain destination link
// rather than reddit's "[link]" marker.
func firstSummaryLink(htmlContent string) (string, bool) {
	if htmlContent == "" {
		return "", false
	}
	doc, err := xhtml.Parse(strings.NewReader(htmlContent))
	if err != nil {
		return "", false
	}
	var find func(*xhtml.Node) (string, bool)
	find = func(n *xhtml.Node) (string, bool) {
		if n.Type == xhtml.ElementNode && n.Data == "a" {
			for _, a := range n.Attr {
				if strings.ToLower(a.Key) != "href" {
					continue
				}
				u, err := url.Parse(a.Val)
				if err == nil && (u.Scheme == "http" || u.Scheme == "https") {
					return u.String(), true
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if u, ok := find(c); ok {
				return u, true
			}
		}
		return "", false
	}
	return find(doc)
}

// nodeText returns the concatenated text of a node.
func nodeText(n *xhtml.Node) string {
	var b strings.Builder
	var walk func(*xhtml.Node)
	walk = func(x *xhtml.Node) {
		if x.Type == xhtml.TextNode {
			b.WriteString(x.Data)
		}
		for c := x.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}
