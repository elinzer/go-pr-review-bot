package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Slack struct {
	webhookURL string
	http       *http.Client
}

func NewSlack(webhookURL string, timeout time.Duration) *Slack {
	return &Slack{
		webhookURL: webhookURL,
		http:       &http.Client{Timeout: timeout},
	}
}

type payload struct {
	Text   string  `json:"text"`
	Blocks []block `json:"blocks,omitempty"`
}

func (s *Slack) PostBriefing(ctx context.Context, m BriefingMessage) error {
	return s.post(ctx, payload{Text: RenderBriefingText(m), Blocks: briefingBlocks(m)})
}

func (s *Slack) PostTooLarge(ctx context.Context, m TooLargeMessage) error {
	return s.post(ctx, payload{Text: RenderTooLargeText(m)})
}

func (s *Slack) PostText(ctx context.Context, text string) error {
	return s.post(ctx, payload{Text: text})
}

func (s *Slack) post(ctx context.Context, p payload) error {
	body, err := json.Marshal(p)
	if err != nil {
		return fmt.Errorf("encoding slack message: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.webhookURL, bytes.NewReader(body))
	if err != nil {
		return errors.New("building slack request: invalid webhook URL")
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := s.http.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("posting to slack: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		reply, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("posting to slack: status %d: %s", resp.StatusCode, strings.TrimSpace(string(reply)))
	}
	return nil
}
