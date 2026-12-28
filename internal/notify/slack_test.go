package notify

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPostBriefingSendsTextAndBlocks(t *testing.T) {
	var body map[string]any
	var method, contentType string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = r.Method
		contentType = r.Header.Get("Content-Type")
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decoding request: %v", err)
		}
		w.Write([]byte("ok"))
	}))
	defer srv.Close()

	m := sampleMessage()
	if err := NewSlack(srv.URL, 5*time.Second).PostBriefing(context.Background(), m); err != nil {
		t.Fatalf("PostBriefing error: %v", err)
	}

	if method != http.MethodPost {
		t.Errorf("method = %q, want POST", method)
	}
	if contentType != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", contentType)
	}
	if want := RenderBriefingText(m); body["text"] != want {
		t.Errorf("text = %v, want %q", body["text"], want)
	}
	if blocks, _ := body["blocks"].([]any); len(blocks) == 0 {
		t.Errorf("blocks = %v, want a non-empty array", body["blocks"])
	}
}

func TestPostReturnsErrorOnNon2xx(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte("invalid_blocks"))
	}))
	defer srv.Close()

	err := NewSlack(srv.URL, 5*time.Second).PostBriefing(context.Background(), sampleMessage())
	if err == nil {
		t.Fatal("want an error for a 400")
	}
	checkContains(t, err.Error(), "400", "invalid_blocks")
}

func TestPostErrorHidesWebhookURL(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	slack := NewSlack(srv.URL+"/services/SECRET", 5*time.Second)
	srv.Close()

	err := slack.PostText(context.Background(), "hi")
	if err == nil {
		t.Fatal("want an error when Slack is unreachable")
	}
	if strings.Contains(err.Error(), "SECRET") {
		t.Errorf("error leaks the webhook URL: %v", err)
	}
}
