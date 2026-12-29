package ghclient

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

type searchResponse struct {
	Items []struct {
		HTMLURL       string `json:"html_url"`
		Number        int    `json:"number"`
		Title         string `json:"title"`
		RepositoryURL string `json:"repository_url"`
	} `json:"items"`
}

type pullResponse struct {
	HTMLURL string `json:"html_url"`
	Number  int    `json:"number"`
	Title   string `json:"title"`
	Body    string `json:"body"`
	Head    struct {
		SHA string `json:"sha"`
		Ref string `json:"ref"`
	} `json:"head"`
}

func (c *Client) searchQuery() string {
	cutoff := c.Now().UTC().AddDate(0, 0, -c.maxAgeDays).Format("2006-01-02")
	return fmt.Sprintf(
		"is:pr is:open -is:draft -author:@me team-review-requested:%s created:>=%s",
		c.teamSlug, cutoff,
	)
}

func repoFromURL(repositoryURL string) (owner, repo string, err error) {
	_, after, found := strings.Cut(repositoryURL, "/repos/")
	if !found {
		return "", "", fmt.Errorf("repository_url %q has no /repos/ segment", repositoryURL)
	}
	parts := strings.Split(strings.Trim(after, "/"), "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", "", fmt.Errorf("repository_url %q does not name owner/repo", repositoryURL)
	}
	return parts[0], parts[1], nil
}

func (c *Client) ListTeamReviewRequests(ctx context.Context) ([]models.PullRequestSummary, error) {
	path := "/search/issues?q=" + url.QueryEscape(c.searchQuery())

	var results searchResponse
	if err := c.doWithRetry(ctx, "GET", path, nil, &results); err != nil {
		return nil, fmt.Errorf("searching for team review requests: %w", err)
	}

	summaries := make([]models.PullRequestSummary, 0, len(results.Items))
	for _, item := range results.Items {
		owner, repo, err := repoFromURL(item.RepositoryURL)
		if err != nil {
			return nil, err
		}

		var pull pullResponse
		detailPath := fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, item.Number)
		if err := c.doWithRetry(ctx, "GET", detailPath, nil, &pull); err != nil {
			return nil, fmt.Errorf("fetching %s/%s#%d: %w", owner, repo, item.Number, err)
		}

		summaries = append(summaries, models.PullRequestSummary{
			URL:          item.HTMLURL,
			RepoFullName: owner + "/" + repo,
			Number:       item.Number,
			Title:        item.Title,
			HeadSHA:      pull.Head.SHA,
			Body:         pull.Body,
			Branch:       pull.Head.Ref,
		})
	}

	return summaries, nil
}
