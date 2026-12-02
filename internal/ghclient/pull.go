package ghclient

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

func (c *Client) GetPullRequest(ctx context.Context, prURL string) (models.PullRequestSummary, error) {
	owner, repo, number, err := parsePRURL(prURL)
	if err != nil {
		return models.PullRequestSummary{}, err
	}

	var pull pullResponse
	path := fmt.Sprintf("/repos/%s/%s/pulls/%d", owner, repo, number)
	if err := c.doWithRetry(ctx, "GET", path, nil, &pull); err != nil {
		return models.PullRequestSummary{}, fmt.Errorf("fetching %s/%s#%d: %w", owner, repo, number, err)
	}

	return models.PullRequestSummary{
		URL:          pull.HTMLURL,
		RepoFullName: owner + "/" + repo,
		Number:       pull.Number,
		Title:        pull.Title,
		HeadSHA:      pull.Head.SHA,
		Body:         pull.Body,
		Branch:       pull.Head.Ref,
	}, nil
}

func parsePRURL(prURL string) (owner, repo string, number int, err error) {
	invalid := fmt.Errorf("%q is not a GitHub pull request URL (want https://github.com/{owner}/{repo}/pull/{number})", prURL)

	u, err := url.Parse(prURL)
	if err != nil || u.Host != "github.com" {
		return "", "", 0, invalid
	}

	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 4 || len(parts) > 5 || parts[0] == "" || parts[1] == "" || parts[2] != "pull" {
		return "", "", 0, invalid
	}
	if len(parts) == 5 && parts[4] != "files" {
		return "", "", 0, invalid
	}

	number, err = strconv.Atoi(parts[3])
	if err != nil || number <= 0 {
		return "", "", 0, invalid
	}
	return parts[0], parts[1], number, nil
}
