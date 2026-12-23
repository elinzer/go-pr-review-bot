package anthropicclient

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/elinzer/go-pr-review-bot/internal/briefer"
	"github.com/elinzer/go-pr-review-bot/internal/models"
)

const maxTokens = 16000

var _ briefer.MessageCreator = (*Client)(nil)

type Client struct {
	api   anthropic.Client
	model string
}

func New(apiKey, model string, timeout time.Duration, opts ...option.RequestOption) *Client {
	base := []option.RequestOption{
		option.WithAPIKey(apiKey),
		option.WithRequestTimeout(timeout),
	}
	return &Client{
		api:   anthropic.NewClient(append(base, opts...)...),
		model: model,
	}
}

func (c *Client) CreateMessage(ctx context.Context, system, user string, schema map[string]any) (string, models.Usage, error) {
	resp, err := c.api.Beta.Messages.New(ctx, anthropic.BetaMessageNewParams{
		Model:     c.model,
		MaxTokens: maxTokens,
		System:    []anthropic.BetaTextBlockParam{{Text: system}},
		Messages: []anthropic.BetaMessageParam{
			anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(user)),
		},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffortHigh,
			Format: anthropic.BetaJSONOutputFormatParam{Schema: schema},
		},
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
	})
	if err != nil {
		return "", models.Usage{}, fmt.Errorf("calling anthropic: %w", err)
	}

	usage := models.Usage{
		Model:        resp.Model,
		InputTokens:  resp.Usage.InputTokens,
		OutputTokens: resp.Usage.OutputTokens,
	}

	switch resp.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return "", usage, fmt.Errorf("refused: %s", resp.StopDetails.Category)
	case anthropic.BetaStopReasonMaxTokens:
		return "", usage, fmt.Errorf("truncated at max_tokens=%d", maxTokens)
	}

	for _, block := range resp.Content {
		if text, ok := block.AsAny().(anthropic.BetaTextBlock); ok {
			return text.Text, usage, nil
		}
	}
	return "", usage, errors.New("no text content")
}
