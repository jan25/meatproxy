// Package oc wraps the OpenCode CLI as a harness provider.
package oc

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"time"

	"github.com/jan25/meatproxy/internal/execx"
	"github.com/jan25/meatproxy/internal/harness"
)

const (
	listTimeout   = 15 * time.Second
	exportTimeout = 60 * time.Second
)

// Provider implements harness.Provider for OpenCode.
type Provider struct{}

func init() { harness.Register(Provider{}) }

func (Provider) Name() string { return "opencode" }
func (Provider) Global() bool { return false } // session list is scoped to a project directory

type listItem struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Created   int64  `json:"created"`
	Updated   int64  `json:"updated"`
	Directory string `json:"directory"`
}

// ListSessions returns up to max recent sessions for the project at dir.
func (Provider) ListSessions(ctx context.Context, dir string, max int) ([]harness.Session, error) {
	out, err := execx.RunOK(ctx, dir, listTimeout, "opencode", "session", "list", "--format", "json", "-n", fmt.Sprint(max))
	if err != nil {
		return nil, fmt.Errorf("opencode session list: %w", err)
	}
	if len(out) == 0 {
		return nil, nil
	}
	var items []listItem
	if err := json.Unmarshal(out, &items); err != nil {
		return nil, fmt.Errorf("parse opencode session list: %w", err)
	}
	sessions := make([]harness.Session, len(items))
	for i, item := range items {
		sessions[i] = harness.Session{
			ID: item.ID, Title: item.Title, Directory: item.Directory,
			CreatedAt: item.Created, UpdatedAt: item.Updated,
		}
	}
	return sessions, nil
}

// exportShape mirrors `opencode session export` JSON.
type exportShape struct {
	Messages []struct {
		Type string `json:"type"`
		Text string `json:"text"`
		Body []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	} `json:"messages"`
}

// ExportText returns user prompts and non-reasoning assistant text.
func (Provider) ExportText(ctx context.Context, dir, sessionID string) (string, error) {
	out, err := execx.RunOK(ctx, dir, exportTimeout, "opencode", "session", "export", sessionID)
	if err != nil {
		return "", fmt.Errorf("opencode session export %s: %w", sessionID, err)
	}
	var ex exportShape
	if err := json.Unmarshal(out, &ex); err != nil {
		return "", fmt.Errorf("parse opencode session export: %w", err)
	}
	var b []byte
	for _, m := range ex.Messages {
		switch m.Type {
		case "user":
			if m.Text != "" {
				b = append(b, m.Text...)
				b = append(b, '\n')
			}
		case "assistant":
			for _, part := range m.Body {
				if part.Type == "text" && part.Text != "" {
					b = append(b, part.Text...)
					b = append(b, '\n')
				}
			}
		}
	}
	return string(b), nil
}

// Launch starts a fresh interactive TUI in dir (foreground).
func (Provider) Launch(_ context.Context, dir string) error {
	return runInteractive(dir, []string{"opencode", dir})
}

// Resume continues an existing session in dir (foreground).
func (Provider) Resume(_ context.Context, dir, sessionID string) error {
	return runInteractive(dir, []string{"opencode", dir, "--session", sessionID})
}

// runInteractive hands the terminal to the TUI: inherited stdio, no timeout,
// no output capture. Deliberately outside execx.
func runInteractive(dir string, argv []string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
