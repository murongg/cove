package bots

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	EventGitHubReviewRequested = "github.review_requested"
	EventGitHubCIFailed        = "github.ci_failed"
	EventLinearAssigned        = "linear.assigned"
)

// ExternalTriggerEvent represents one newly observed GitHub or Linear event
// returned by local incremental polling (zero cloud webhook/relay).
type ExternalTriggerEvent struct {
	ID      string // Stable dedup ID (e.g. "gh:pr:owner/repo#42:2026-12-14T..." or "lin:ENG-123")
	Title   string
	URL     string
	Summary string
}

// EventPoller fetches newly matching events for an event-driven automation rule.
type EventPoller func(ctx context.Context, bot *Bot, au Automation) ([]ExternalTriggerEvent, error)

// NormalizeEventSource validates and normalizes supported local polling event sources.
func NormalizeEventSource(raw string) (source, humanLabel string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case EventGitHubReviewRequested, "github.pr", "gh.review_requested":
		return EventGitHubReviewRequested, "On GitHub PR review requested", true
	case EventGitHubCIFailed, "github.ci", "gh.ci_failed":
		return EventGitHubCIFailed, "On GitHub CI failure", true
	case EventLinearAssigned, "linear.issue", "linear.assigned_to_me":
		return EventLinearAssigned, "On Linear issue assigned", true
	default:
		return "", "", false
	}
}

// PollExternalEvents performs 100% local HTTPS polling against GitHub or Linear
// using credentials stored in Manager's SecretStore (or local `gh auth token`).
func (m *Manager) PollExternalEvents(ctx context.Context, client *http.Client, bot *Bot, au Automation) ([]ExternalTriggerEvent, error) {
	if client == nil {
		client = &http.Client{Timeout: 12 * time.Second}
	}
	src, _, ok := NormalizeEventSource(au.EventSource)
	if !ok {
		return nil, fmt.Errorf("unsupported event source %q", au.EventSource)
	}
	switch src {
	case EventGitHubReviewRequested:
		tok := m.resolveConnectorToken(ctx, bot, ConnectorGitHub, true)
		if tok == "" {
			return nil, fmt.Errorf("github credentials not configured")
		}
		return pollGitHubReviewRequested(ctx, client, tok, strings.TrimSpace(au.EventFilter))
	case EventGitHubCIFailed:
		tok := m.resolveConnectorToken(ctx, bot, ConnectorGitHub, true)
		if tok == "" {
			return nil, fmt.Errorf("github credentials not configured")
		}
		return pollGitHubCIFailed(ctx, client, tok, strings.TrimSpace(au.EventFilter))
	case EventLinearAssigned:
		tok := m.resolveConnectorToken(ctx, bot, ConnectorLinear, false)
		if tok == "" {
			return nil, fmt.Errorf("linear credentials not configured")
		}
		return pollLinearAssigned(ctx, client, tok, strings.TrimSpace(au.EventFilter))
	default:
		return nil, fmt.Errorf("unsupported event source %q", src)
	}
}

func (m *Manager) resolveConnectorToken(ctx context.Context, bot *Bot, kind ConnectorKind, allowLocalCLI bool) string {
	if m.secrets != nil && bot != nil {
		for _, c := range bot.Connectors {
			if c.Kind == kind && c.Enabled && c.SecretRef != "" {
				if raw, err := m.secrets.Get(c.SecretRef); err == nil {
					if tok, _ := ParseStoredMCPSecret(raw); tok != "" {
						return tok
					}
				}
			}
		}
	}
	if prof, ok := m.ReusableConnector(kind); ok && m.secrets != nil && prof.SecretRef != "" {
		if raw, err := m.secrets.Get(prof.SecretRef); err == nil {
			if tok, _ := ParseStoredMCPSecret(raw); tok != "" {
				return tok
			}
		}
	}
	if allowLocalCLI {
		if tok, err := ReadLocalCLIToken(ctx, kind); err == nil && tok != "" {
			return tok
		}
	}
	return ""
}

var (
	githubAPIBaseURL = "https://api.github.com"
	linearGraphQLURL = "https://api.linear.app/graphql"
)

func pollGitHubReviewRequested(ctx context.Context, client *http.Client, token, repoFilter string) ([]ExternalTriggerEvent, error) {
	q := "is:pr is:open review-requested:@me"
	if repoFilter != "" && strings.Contains(repoFilter, "/") {
		q += " repo:" + repoFilter
	}
	reqURL := strings.TrimRight(githubAPIBaseURL, "/") + "/search/issues?per_page=10&sort=updated&q=" + url.QueryEscape(q)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Cove/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("github search HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var payload struct {
		Items []struct {
			ID        int64  `json:"id"`
			Number    int    `json:"number"`
			Title     string `json:"title"`
			HTMLURL   string `json:"html_url"`
			UpdatedAt string `json:"updated_at"`
			User      struct {
				Login string `json:"login"`
			} `json:"user"`
		} `json:"items"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]ExternalTriggerEvent, 0, len(payload.Items))
	for _, it := range payload.Items {
		out = append(out, ExternalTriggerEvent{
			ID:      fmt.Sprintf("gh:pr:%d", it.ID),
			Title:   fmt.Sprintf("PR #%d: %s", it.Number, it.Title),
			URL:     it.HTMLURL,
			Summary: fmt.Sprintf("GitHub PR #%d (%s) by @%s requested your review: %s", it.Number, it.Title, it.User.Login, it.HTMLURL),
		})
	}
	return out, nil
}

func pollGitHubCIFailed(ctx context.Context, client *http.Client, token, repoFilter string) ([]ExternalTriggerEvent, error) {
	if repoFilter == "" || !strings.Contains(repoFilter, "/") {
		return nil, fmt.Errorf("github.ci_failed requires filter in owner/repo format")
	}
	reqURL := strings.TrimRight(githubAPIBaseURL, "/") + "/repos/" + repoFilter + "/actions/runs?status=failure&per_page=5"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "Cove/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("github actions HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var payload struct {
		WorkflowRuns []struct {
			ID         int64  `json:"id"`
			Name       string `json:"name"`
			HeadBranch string `json:"head_branch"`
			HTMLURL    string `json:"html_url"`
			Conclusion string `json:"conclusion"`
		} `json:"workflow_runs"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	out := make([]ExternalTriggerEvent, 0, len(payload.WorkflowRuns))
	for _, r := range payload.WorkflowRuns {
		out = append(out, ExternalTriggerEvent{
			ID:      fmt.Sprintf("gh:run:%d", r.ID),
			Title:   fmt.Sprintf("CI Failed: %s (%s)", r.Name, r.HeadBranch),
			URL:     r.HTMLURL,
			Summary: fmt.Sprintf("GitHub Actions workflow %q failed on %s (%s): %s", r.Name, repoFilter, r.HeadBranch, r.HTMLURL),
		})
	}
	return out, nil
}

func pollLinearAssigned(ctx context.Context, client *http.Client, token, teamFilter string) ([]ExternalTriggerEvent, error) {
	body, _ := json.Marshal(map[string]any{
		"query": `query { viewer { assignedIssues(first: 10, filter: { state: { type: { nin: ["completed", "canceled"] } } }) { nodes { id identifier title url team { key name } } } } }`,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, linearGraphQLURL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Cove/1.0")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("linear graphql HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var payload struct {
		Data struct {
			Viewer struct {
				AssignedIssues struct {
					Nodes []struct {
						ID         string `json:"id"`
						Identifier string `json:"identifier"`
						Title      string `json:"title"`
						URL        string `json:"url"`
						Team       struct {
							Key  string `json:"key"`
							Name string `json:"name"`
						} `json:"team"`
					} `json:"nodes"`
				} `json:"assignedIssues"`
			} `json:"viewer"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&payload); err != nil {
		return nil, err
	}
	filterLower := strings.ToLower(strings.TrimSpace(teamFilter))
	out := make([]ExternalTriggerEvent, 0, len(payload.Data.Viewer.AssignedIssues.Nodes))
	for _, n := range payload.Data.Viewer.AssignedIssues.Nodes {
		if filterLower != "" && !strings.EqualFold(n.Team.Key, filterLower) && !strings.EqualFold(n.Team.Name, filterLower) {
			continue
		}
		out = append(out, ExternalTriggerEvent{
			ID:      "lin:" + n.ID,
			Title:   fmt.Sprintf("%s: %s", n.Identifier, n.Title),
			URL:     n.URL,
			Summary: fmt.Sprintf("Linear issue %s (%s) assigned to you: %s", n.Identifier, n.Title, n.URL),
		})
	}
	return out, nil
}
