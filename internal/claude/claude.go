// Package claude implements harness.Provider by reading Claude Code's local
// JSONL transcripts (~/.claude/projects/**/*.jsonl).
package claude

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jan25/meatproxy/internal/harness"
)

// Provider implements harness.Provider for Claude Code.
type Provider struct{}

func init() { harness.Register(Provider{}) }

func (Provider) Name() string { return "claude" }
func (Provider) Global() bool { return true }

// MEATPROXY_CLAUDE_DIR overrides the transcript root (used in tests).
func root() string {
	if dir := os.Getenv("MEATPROXY_CLAUDE_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".claude", "projects")
}

type entry struct {
	Type      string          `json:"type"`
	SessionID string          `json:"sessionId"`
	CWD       string          `json:"cwd"`
	Timestamp string          `json:"timestamp"`
	Message   json.RawMessage `json:"message"`
}

type message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
}

var reminderRe = regexp.MustCompile(`(?s)<system-reminder>.*?</system-reminder>`)

func textOf(content json.RawMessage) string {
	var plain string
	if json.Unmarshal(content, &plain) == nil {
		return strings.TrimSpace(reminderRe.ReplaceAllString(plain, ""))
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &parts) != nil {
		return ""
	}
	var b strings.Builder
	for _, part := range parts {
		if part.Type == "text" && part.Text != "" {
			b.WriteString(strings.TrimSpace(reminderRe.ReplaceAllString(part.Text, "")))
			b.WriteByte('\n')
		}
	}
	return strings.TrimSpace(b.String())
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
	f, err := os.Open(path)
	if err != nil {
		return session, "", err
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	firstPrompt := ""
	for dec.More() {
		var e entry
		if err := dec.Decode(&e); err != nil {
			continue // tolerate truncated final line
		}
		ms := timestampOf(e.Timestamp, info.ModTime())
		if session.ID == "" && e.SessionID != "" {
			session.ID = e.SessionID
			session.CreatedAt = ms
		}
		if e.SessionID == session.ID && ms > session.UpdatedAt {
			session.UpdatedAt = ms
		}
		if e.Type != "user" && e.Type != "assistant" {
			continue
		}
		var m message
		if json.Unmarshal(e.Message, &m) != nil {
			continue
		}
		text := textOf(m.Content)
		if text == "" {
			continue
		}
		if e.Type == "user" {
			if session.Directory == "" {
				session.Directory = e.CWD
			}
			if firstPrompt == "" {
				firstPrompt = text
			}
		}
		body.WriteString(text)
		body.WriteByte('\n')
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
		session.Title = "Claude " + session.ID[:min(8, len(session.ID))]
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
	// Newest files first; reading every transcript is unnecessary for a list.
	sort.Slice(out, func(i, j int) bool {
		a, _ := os.Stat(out[i])
		b, _ := os.Stat(out[j])
		return a.ModTime().After(b.ModTime())
	})
	return out, nil
}

// ListSessions scans transcripts globally and returns the newest sessions.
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

// Launch starts a fresh Claude Code session in dir (foreground).
func (Provider) Launch(_ context.Context, dir string) error {
	return runInteractive(dir, []string{"claude"})
}

// Resume continues a Claude Code session in dir (foreground).
func (Provider) Resume(_ context.Context, dir, sessionID string) error {
	return runInteractive(dir, []string{"claude", "--resume", sessionID})
}

func runInteractive(dir string, argv []string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}
