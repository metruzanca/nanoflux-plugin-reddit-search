package redditsearch

import (
	"strings"

	oldreddit "github.com/metruzanca/old-reddit-client"

	"github.com/metruzanca/nanoflux/pluginapi"
)

// Config carries the reddit account used to read search results. It is set on
// the plugin by the host through Configure (the admin edits it in the app), not
// read from a file or environment.
//
// The plugin reads reddit with a pasted reddit_session cookie. There is no
// username/password login.
type Config struct {
	// Session is the value of the reddit_session cookie from a logged-in
	// session.
	Session string
	// IncludeNSFW requests NSFW results (reddit's include_over_18=on).
	IncludeNSFW bool
}

// Complete reports whether a session cookie is present.
func (c Config) Complete() bool {
	return strings.TrimSpace(c.Session) != ""
}

// Settings declares the account and options the plugin needs. The secret field
// is write-only so the app never renders the stored value back. The session
// field's help carries the signed-in account name when it is known.
func (p *Plugin) Settings() []pluginapi.SettingField {
	p.maybeFetchAccount()
	return []pluginapi.SettingField{
		{
			Name:  "session",
			Label: "reddit_session cookie",
			Kind:  "password",
			Help:  p.sessionHelp(),
		},
		{
			Name:        "include_nsfw",
			Label:       "include NSFW results",
			Kind:        "bool",
			Placeholder: "include NSFW results",
			Help:        "Adds reddit's include_over_18=on. A feed URL that already sets include_over_18 always keeps it on.",
		},
	}
}

// Configure caches the account the host pushed. It drops the cached account name
// since the session may have changed, then starts a background lookup of the
// account the new session belongs to. The library client's gallery cache is
// kept.
func (p *Plugin) Configure(values map[string]string) {
	cfg := Config{
		Session:     strings.TrimSpace(values["session"]),
		IncludeNSFW: settingBool(values["include_nsfw"]),
	}
	p.mu.Lock()
	p.cfg = cfg
	p.account = ""
	p.accountFetching = false
	client := p.client
	p.mu.Unlock()

	if client == nil {
		client = p.oldClient()
	}
	client.SetAuth(oldreddit.Auth{Session: cfg.Session})
	client.SetOptions(oldreddit.Options{IncludeNSFW: cfg.IncludeNSFW})
	p.maybeFetchAccount()
}

// settingBool reads a bool setting stored as "1"/"0" (older values may be
// "on"/"true"/"yes").
func settingBool(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "on", "true", "yes":
		return true
	}
	return false
}
