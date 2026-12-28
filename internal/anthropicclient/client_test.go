package anthropicclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"github.com/elinzer/go-pr-review-bot/internal/models"
)

var testSchema = map[string]any{
	"type":                 "object",
	"properties":           map[string]any{"pr_summary": map[string]any{"type": "string"}},
	"required":             []string{"pr_summary"},
	"additionalProperties": false,
}

func newTestClient(t *testing.T, handler http.HandlerFunc) *Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return New("test-key", "claude-opus-5-5", 5*time.Second,
		option.WithBaseURL(srv.URL),
		option.WithMaxRetries(0),
	)
}

func respondWith(t *testing.T, response string) *Client {
	t.Helper()
	return newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(response))
	})
}

func TestCreateMessageSendsBriefingRequest(t *testing.T) {
	var body map[string]any
	var header http.Header
	var path string

	c := newTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		header = r.Header.Clone()
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decoding request: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{
			"id": "m", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
			"content": [{"type": "text", "text": "{\"pr_summary\":\"x\"}"}],
			"stop_reason": "end_turn",
			"usage": {"input_tokens": 1200, "output_tokens": 300}
		}`))
	})

	text, usage, err := c.CreateMessage(context.Background(), "be brief", "the PR", testSchema)
	if err != nil {
		t.Fatalf("CreateMessage error: %v", err)
	}
	if want := `{"pr_summary":"x"}`; text != want {
		t.Errorf("text = %q, want %q", text, want)
	}
	if want := (models.Usage{Model: "claude-opus-5-5", InputTokens: 1200, OutputTokens: 300}); usage != want {
		t.Errorf("usage = %+v, want %+v", usage, want)
	}

	if path != "/v1/messages" {
		t.Errorf("path = %q, want /v1/messages", path)
	}
	if got := header.Get("Authorization"); got != "Bearer test-key" {
		t.Errorf("authorization = %q, want %q", got, "Bearer test-key")
	}
	if got := strings.Join(header.Values("Anthropic-Beta"), ","); !strings.Contains(got, "server-side-fallback-2026-07-01") {
		t.Errorf("anthropic-beta = %q, want the server-side fallback beta", got)
	}

	for key, want := range map[string]any{
		"model":      "claude-opus-5-5",
		"max_tokens": 16000.0,
		"fallbacks":  "default",
	} {
		if body[key] != want {
			t.Errorf("%s = %v, want %v", key, body[key], want)
		}
	}
	for _, key := range []string{"thinking", "temperature"} {
		if got, ok := body[key]; ok {
			t.Errorf("%s = %v, want it left out", key, got)
		}
	}

	config, _ := body["output_config"].(map[string]any)
	if config["effort"] != "high" {
		t.Errorf("effort = %v, want high", config["effort"])
	}
	format, _ := config["format"].(map[string]any)
	if format["type"] != "json_schema" {
		t.Errorf("format type = %v, want json_schema", format["type"])
	}
	schema, _ := format["schema"].(map[string]any)
	if properties, _ := schema["properties"].(map[string]any); properties["pr_summary"] == nil {
		t.Errorf("schema = %v, want it to define pr_summary", schema)
	}

	encoded, err := json.Marshal([]any{body["system"], body["messages"]})
	if err != nil {
		t.Fatalf("encoding prompts: %v", err)
	}
	for _, want := range []string{"be brief", "the PR"} {
		if !strings.Contains(string(encoded), want) {
			t.Errorf("request is missing %q: %s", want, encoded)
		}
	}
}

func TestCreateMessageReportsFallbackModelInUsage(t *testing.T) {
	c := respondWith(t, `{
		"id": "m", "type": "message", "role": "assistant", "model": "claude-opus-4-8",
		"content": [
			{"type": "fallback", "from": {"model": "claude-opus-5-5"}, "to": {"model": "claude-opus-4-8"}},
			{"type": "text", "text": "{}"}
		],
		"stop_reason": "end_turn",
		"usage": {"input_tokens": 10, "output_tokens": 5}
	}`)

	text, usage, err := c.CreateMessage(context.Background(), "s", "u", testSchema)
	if err != nil {
		t.Fatalf("CreateMessage error: %v", err)
	}
	if text != "{}" {
		t.Errorf("text = %q, want {}", text)
	}
	if usage.Model != "claude-opus-4-8" {
		t.Errorf("usage.Model = %q, want claude-opus-4-8", usage.Model)
	}
}

func TestCreateMessageRefusal(t *testing.T) {
	c := respondWith(t, `{
		"id": "m", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
		"content": [],
		"stop_reason": "refusal",
		"stop_details": {"type": "refusal", "category": "cyber"},
		"usage": {"input_tokens": 500, "output_tokens": 0}
	}`)

	_, usage, err := c.CreateMessage(context.Background(), "s", "u", testSchema)
	if err == nil || !strings.Contains(err.Error(), "refused: cyber") {
		t.Errorf("error = %v, want it to contain %q", err, "refused: cyber")
	}
	if usage.InputTokens != 500 {
		t.Errorf("usage.InputTokens = %d, want 500", usage.InputTokens)
	}
}

func TestCreateMessageMaxTokens(t *testing.T) {
	c := respondWith(t, `{
		"id": "m", "type": "message", "role": "assistant", "model": "claude-opus-5-5",
		"content": [{"type": "text", "text": "{\"pr_sum"}],
		"stop_reason": "max_tokens",
		"usage": {"input_tokens": 500, "output_tokens": 16000}
	}`)

	_, usage, err := c.CreateMessage(context.Background(), "s", "u", testSchema)
	if err == nil || !strings.Contains(err.Error(), "max_tokens") {
		t.Errorf("error = %v, want it to mention max_tokens", err)
	}
	if usage.OutputTokens != 16000 {
		t.Errorf("usage.OutputTokens = %d, want 16000", usage.OutputTokens)
	}
}
