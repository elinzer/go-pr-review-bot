package jira

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

var keyRE = regexp.MustCompile(`\b([A-Z]{2,}-\d+)\b`)

type Client struct {
	BaseURL string

	email    string
	apiToken string
	http     *http.Client
}

func New(baseURL, email, apiToken string, timeout time.Duration) *Client {
	return &Client{
		BaseURL:  strings.TrimRight(baseURL, "/"),
		email:    email,
		apiToken: apiToken,
		http:     &http.Client{Timeout: timeout},
	}
}

type issueRef struct {
	Key    string `json:"key"`
	Fields struct {
		Summary string `json:"summary"`
	} `json:"fields"`
}

type issueLink struct {
	Type struct {
		Inward  string `json:"inward"`
		Outward string `json:"outward"`
	} `json:"type"`
	InwardIssue  *issueRef `json:"inwardIssue"`
	OutwardIssue *issueRef `json:"outwardIssue"`
}

type issueResponse struct {
	Key    string `json:"key"`
	Fields struct {
		Summary     string      `json:"summary"`
		Description any         `json:"description"`
		Parent      *issueRef   `json:"parent"`
		IssueLinks  []issueLink `json:"issuelinks"`
	} `json:"fields"`
}

func ExtractKey(branch, body string, projectKeys []string) string {
	if m := keyRE.FindStringSubmatch(branch); m != nil {
		return m[1]
	}
	for _, m := range keyRE.FindAllStringSubmatch(body, -1) {
		key := m[1]
		project, _, _ := strings.Cut(key, "-")
		if len(projectKeys) == 0 || slices.Contains(projectKeys, project) {
			return key
		}
	}
	return ""
}

func (c *Client) FetchTicket(ctx context.Context, key string) (*models.JiraContext, error) {
	if key == "" {
		return nil, errors.New("fetching jira ticket: empty key")
	}

	query := url.Values{"fields": {"summary,description,parent,issuelinks"}}
	endpoint := c.BaseURL + "/rest/api/3/issue/" + url.PathEscape(key) + "?" + query.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("building jira request for %s: %w", key, err)
	}
	req.SetBasicAuth(c.email, c.apiToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching jira ticket %s: %w", key, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		slog.Warn("Jira auth failed, check JIRA_API_TOKEN", "status", resp.StatusCode, "key", key)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching jira ticket %s: status %d", key, resp.StatusCode)
	}

	var issue issueResponse
	if err := json.NewDecoder(resp.Body).Decode(&issue); err != nil {
		return nil, fmt.Errorf("decoding jira ticket %s (status %d): %w", key, resp.StatusCode, err)
	}

	ticket := &models.JiraContext{
		Key:         cmp.Or(issue.Key, key),
		Title:       issue.Fields.Summary,
		Description: strings.TrimSpace(adfToText(issue.Fields.Description, 0)),
	}
	if parent := issue.Fields.Parent; parent != nil {
		ticket.Epic = parent.Key + ": " + parent.Fields.Summary
	}
	for _, link := range issue.Fields.IssueLinks {
		if s := linkedIssue(link); s != "" {
			ticket.LinkedIssues = append(ticket.LinkedIssues, s)
		}
	}
	return ticket, nil
}

func linkedIssue(link issueLink) string {
	relation, issue := link.Type.Outward, link.OutwardIssue
	if issue == nil {
		relation, issue = link.Type.Inward, link.InwardIssue
	}
	if issue == nil {
		return ""
	}
	return fmt.Sprintf("%s %s: %s", cmp.Or(relation, "relates to"), issue.Key, issue.Fields.Summary)
}

func adfToText(node any, depth int) string {
	switch n := node.(type) {
	case string:
		return n
	case []any:
		var b strings.Builder
		for _, child := range n {
			b.WriteString(adfToText(child, depth))
		}
		return b.String()
	case map[string]any:
		return nodeToText(n, depth)
	default:
		return ""
	}
}

func nodeToText(node map[string]any, depth int) string {
	attrs := obj(node, "attrs")

	switch str(node, "type") {
	case "text":
		return str(node, "text")
	case "hardBreak":
		return "\n"
	case "inlineCard", "blockCard", "embedCard":
		return str(attrs, "url")
	case "mention", "emoji":
		return str(attrs, "text")
	case "bulletList", "orderedList":
		return listToText(node, depth) + "\n"
	case "heading":
		level := max(num(attrs, "level", 1), 0)
		return strings.Repeat("#", level) + " " + adfToText(node["content"], depth) + "\n"
	case "paragraph", "codeBlock", "blockquote", "panel", "tableRow":
		return adfToText(node["content"], depth) + "\n\n"
	default:
		return adfToText(node["content"], depth)
	}
}

func listToText(node map[string]any, depth int) string {
	ordered := str(node, "type") == "orderedList"
	start := num(obj(node, "attrs"), "order", 1)
	indent := strings.Repeat("  ", depth)

	var b strings.Builder
	for i, item := range children(node) {
		var parts []string
		var nested strings.Builder
		for _, child := range children(item) {
			switch str(child, "type") {
			case "bulletList", "orderedList":
				nested.WriteString(listToText(child, depth+1))
			default:
				if text := strings.TrimSpace(adfToText(child, depth)); text != "" {
					parts = append(parts, text)
				}
			}
		}

		marker := "-"
		if ordered {
			marker = fmt.Sprintf("%d.", start+i)
		}
		b.WriteString(indent + marker + " " + strings.Join(parts, " ") + "\n")
		b.WriteString(nested.String())
	}
	return b.String()
}

func children(node map[string]any) []map[string]any {
	content, _ := node["content"].([]any)
	var nodes []map[string]any
	for _, c := range content {
		if n, ok := c.(map[string]any); ok {
			nodes = append(nodes, n)
		}
	}
	return nodes
}

func str(m map[string]any, key string) string {
	s, _ := m[key].(string)
	return s
}

func obj(m map[string]any, key string) map[string]any {
	o, _ := m[key].(map[string]any)
	return o
}

func num(m map[string]any, key string, fallback int) int {
	if n, ok := m[key].(float64); ok {
		return int(n)
	}
	return fallback
}
