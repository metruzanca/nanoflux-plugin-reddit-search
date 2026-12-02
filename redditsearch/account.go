package redditsearch

import (
	"context"
)

// sessionHelp describes the session setting and, when known, the account it is
// signed in as. Settings is read live when the admin page renders its plugin
// settings, so the name appears without a restart.
func (p *Plugin) sessionHelp() string {
	const base = "Recommended. From a logged-in old.reddit.com session: DevTools → Application → Cookies → reddit_session. Skips login and is more reliable than a password."
	p.mu.Lock()
	account := p.account
	username := p.cfg.Username
	p.mu.Unlock()
	if account != "" {
		return "Signed in as u/" + account + ". " + base
	}
	if username != "" {
		return "Logging in as u/" + username + ". " + base
	}
	return base
}

// maybeFetchAccount starts one background lookup of the signed-in account when a
// session is configured and the name is not cached. Configure calls it at
// startup and after a settings save, and Settings calls it again so a failed
// lookup retries on the next admin page render without blocking the page.
func (p *Plugin) maybeFetchAccount() {
	p.mu.Lock()
	if p.account != "" || p.cfg.Session == "" || p.accountFetching {
		p.mu.Unlock()
		return
	}
	p.accountFetching = true
	session := p.cfg.Session
	p.mu.Unlock()

	go func() {
		name, err := p.oldClient().Account(context.Background())
		p.mu.Lock()
		p.accountFetching = false
		if err == nil && name != "" && p.cfg.Session == session {
			p.account = name
		}
		p.mu.Unlock()
	}()
}
