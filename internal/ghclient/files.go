package ghclient

import (
	"context"
	"fmt"
	"net/url"
	"strings"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

const filesPerPage = 100

type fileResponse struct {
	Filename         string `json:"filename"`
	PreviousFilename string `json:"previous_filename"`
	Status           string `json:"status"`
	Patch            string `json:"patch"`
	Additions        int    `json:"additions"`
	Deletions        int    `json:"deletions"`
}

func (c *Client) GetPRContext(ctx context.Context, summary models.PullRequestSummary) (models.PRContext, error) {
	pr := models.PRContext{Summary: summary}

	for page := 1; ; page++ {
		path := fmt.Sprintf("/repos/%s/pulls/%d/files?per_page=%d&page=%d",
			summary.RepoFullName, summary.Number, filesPerPage, page)

		var batch []fileResponse
		if err := c.doWithRetry(ctx, "GET", path, nil, &batch); err != nil {
			return models.PRContext{}, fmt.Errorf("listing files for %s#%d: %w", summary.RepoFullName, summary.Number, err)
		}

		for _, f := range batch {
			addFile(&pr, f)
		}

		if len(batch) < filesPerPage {
			return pr, nil
		}
	}
}

func addFile(pr *models.PRContext, f fileResponse) {
	renamed := f.Status == "renamed"

	if f.Patch == "" {
		if renamed {
			pr.OtherChanges = append(pr.OtherChanges,
				fmt.Sprintf("renamed: %s -> %s (no content change)", f.PreviousFilename, f.Filename))
		} else {
			pr.OtherChanges = append(pr.OtherChanges,
				fmt.Sprintf("%s: %s (no diff shown: binary or too large)", f.Status, f.Filename))
		}
		return
	}

	change := models.FileChange{
		Path:      f.Filename,
		Status:    f.Status,
		Patch:     f.Patch,
		Additions: f.Additions,
		Deletions: f.Deletions,
	}
	if renamed {
		change.PreviousPath = f.PreviousFilename
	}
	pr.Files = append(pr.Files, change)
}

func (c *Client) GetFileContent(ctx context.Context, repo, filePath, ref string) (string, error) {
	path := fmt.Sprintf("/repos/%s/contents/%s?ref=%s", repo, escapePath(filePath), url.QueryEscape(ref))

	content, err := c.doRaw(ctx, path, acceptRaw)
	if err != nil {
		return "", fmt.Errorf("fetching %s at %s: %w", filePath, ref, err)
	}
	return content, nil
}

func escapePath(p string) string {
	segments := strings.Split(p, "/")
	for i, s := range segments {
		segments[i] = url.PathEscape(s)
	}
	return strings.Join(segments, "/")
}
