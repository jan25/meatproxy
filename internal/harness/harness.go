// Package harness defines the common interface every coding harness wrapper
// implements, plus a registry keyed by harness name.
package harness

import (
	"context"
	"fmt"
	"sort"
)

// Session is a harness session as discovered from that harness's own storage.
type Session struct {
	ID        string
	Title     string
	Directory string
	CreatedAt int64 // unix millis
	UpdatedAt int64 // unix millis
}

// Provider wraps the session-list, transcript-export, and TUI launch/resume
// operations of one coding harness.
type Provider interface {
	Name() string
	// Global reports whether ListSessions sees all projects at once. Scoped
	// providers (OpenCode) must be called once per project directory.
	Global() bool
	ListSessions(ctx context.Context, dir string, max int) ([]Session, error)
	ExportText(ctx context.Context, dir, id string) (string, error)
	Launch(ctx context.Context, dir string) error
	Resume(ctx context.Context, dir, id string) error
}

var registry = map[string]Provider{}

func Register(p Provider) { registry[p.Name()] = p }

func Get(name string) (Provider, error) {
	p, ok := registry[name]
	if !ok {
		return nil, fmt.Errorf("unknown harness %q (available: %v)", name, Names())
	}
	return p, nil
}

func All() []Provider {
	out := make([]Provider, 0, len(registry))
	for _, p := range registry {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

func Names() []string {
	names := make([]string, 0, len(registry))
	for _, p := range registry {
		names = append(names, p.Name())
	}
	sort.Strings(names)
	return names
}
