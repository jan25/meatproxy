// Package codex implements harness.Provider by reading Codex CLI rollout
// transcripts (~/.codex/sessions/**/*.jsonl).
package codex

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jan25/meatproxy/internal/harness"
)

// Provider implements harness.Provider for the Codex CLI.
type Provider struct{}

func init() { harness.Register(Provider{}) }

func (Provider) Name() string { return "codex" }
func (Provider) Global() bool { return true }

// MEATPROXY_CODEX_DIR overrides the rollout root (used in tests).
func root() string {
	if dir := os.Getenv("MEATPROXY_CODEX_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex", "sessions")
}

type line struct {
	Type      string          `json:"type"`
	Timestamp string          `json:"timestamp"`
	Payload   json.RawMessage `json:"payload"`
}

type sessionMeta struct {
	ID        string `json:"id"`
	CWD       string `json:"cwd"`
	Timestamp string `json:"timestamp"`
}

type responseItem struct {
	Type    string `json:"type"`
	Role    string `json:"role"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

func timestampOf(raw string, fallback time.Time) int64 {
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return fallback.UnixMilli()
	}
	return t.UnixMilli()
}

func slice(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func readFile(path string) (harness.Session, string, error) {
	var session harness.Session
	var body strings.Builder
	info, err := os.Stat(path)
	if err != nil {
		return session, "", err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return session, "", err
	}
	var firstPrompt string
	for _, raw := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var l line
		if json.Unmarshal([]byte(raw), &l) != nil {
			continue // tolerate truncated final line
		}
		ms := timestampOf(l.Timestamp, info.ModTime())
		if l.Type == "session_meta" {
			var meta sessionMeta
			if json.Unmarshal(l.Payload, &meta) == nil {
				session.ID = meta.ID
				session.Directory = meta.CWD
				session.CreatedAt = timestampOf(meta.Timestamp, info.ModTime())
				session.UpdatedAt = session.CreatedAt
			}
			continue
		}
		if l.Type != "response_item" {
			continue
		}
		var item responseItem
		if json.Unmarshal(l.Payload, &item) != nil || item.Type != "message" {
			continue
		}
		if item.Role != "user" && item.Role != "assistant" {
			continue
		}
		var text strings.Builder
		for _, part := range item.Content {
			if part.Type == "input_text" || part.Type == "output_text" || part.Type == "text" {
				text.WriteString(part.Text)
				text.WriteByte('\n')
			}
		}
		content := strings.TrimSpace(text.String())
		if content == "" {
			continue
		}
		if item.Role == "user" && firstPrompt == "" &&
			!strings.HasPrefix(content, "# AGENTS.md instructions") {
			firstPrompt = content
		}
		body.WriteString(content)
		body.WriteByte('\n')
		if ms > session.UpdatedAt {
			session.UpdatedAt = ms
		}
	}
	if session.ID == "" {
		session.ID = strings.TrimSuffix(filepath.Base(path), ".jsonl")
	}
	if session.UpdatedAt == 0 {
		session.UpdatedAt = info.ModTime().UnixMilli()
	}
	if firstPrompt != "" {
		session.Title = slice(strings.ReplaceAll(firstPrompt, "\n", " "), 80)
	} else {
		session.Title = "Codex " + session.ID[:min(8, len(session.ID))]
	}
	return session, body.String(), nil
}

func files() ([]string, error) {
	root := root()
	if root == "" {
		return nil, nil
	}
	var out []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip inaccessible paths
		}
		if !d.IsDir() && strings.HasSuffix(path, ".jsonl") {
			out = append(out, path)
		}
		return nil
	})
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool {
		a, _ := os.Stat(out[i])
		b, _ := os.Stat(out[j])
		return a.ModTime().After(b.ModTime())
	})
	return out, nil
}

// ListSessions scans rollouts globally and returns the newest sessions.
func (Provider) ListSessions(_ context.Context, _ string, max int) ([]harness.Session, error) {
	paths, err := files()
	if err != nil {
		return nil, err
	}
	if len(paths) > max*5+50 {
		paths = paths[:max*5+50]
	}
	seen := map[string]bool{}
	var out []harness.Session
	for _, path := range paths {
		s, _, err := readFile(path)
		if err != nil || s.ID == "" || seen[s.ID] {
			continue
		}
		seen[s.ID] = true
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].UpdatedAt > out[j].UpdatedAt })
	if len(out) > max {
		out = out[:max]
	}
	return out, nil
}

// ExportText returns the full searchable transcript of one session.
func (Provider) ExportText(_ context.Context, _, sessionID string) (string, error) {
	paths, err := files()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, path := range paths {
		s, body, err := readFile(path)
		if err == nil && s.ID == sessionID {
			b.WriteString(body)
		}
	}
	return b.String(), nil
}

// Launch starts a fresh Codex session in dir (foreground).
func (Provider) Launch(_ context.Context, dir string) error {
	return runInteractive(dir, []string{"codex"})
}

// Resume continues a Codex session in dir (foreground).
func (Provider) Resume(_ context.Context, dir, sessionID string) error {
	return runInteractive(dir, []string{"codex", "resume", sessionID})
}

func runInteractive(dir string, argv []string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
