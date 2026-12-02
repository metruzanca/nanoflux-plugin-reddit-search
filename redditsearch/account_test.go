package redditsearch

import (
	"strings"
	"testing"
)

func TestSessionHelpShowsAccount(t *testing.T) {
	p := &Plugin{account: "ExampleUser"}
	help := p.sessionHelp()
	if !strings.Contains(help, "Signed in as u/ExampleUser") {
		t.Fatalf("help = %q", help)
	}
}

func TestSessionHelpShowsUsername(t *testing.T) {
	p := &Plugin{cfg: Config{Username: "ExampleUser"}}
	help := p.sessionHelp()
	if !strings.Contains(help, "Logging in as u/ExampleUser") {
		t.Fatalf("help = %q", help)
	}
}

func TestSettingsShowsSignedInAccount(t *testing.T) {
	p := &Plugin{account: "ExampleUser"}
	var sessionHelp string
	for _, f := range p.Settings() {
		if f.Name == "session" {
			sessionHelp = f.Help
		}
	}
	if !strings.Contains(sessionHelp, "Signed in as u/ExampleUser") {
		t.Fatalf("session help = %q", sessionHelp)
	}
}
