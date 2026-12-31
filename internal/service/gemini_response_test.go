package service

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func generateFrom(t *testing.T, status int, body string) (string, error) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	t.Cleanup(server.Close)

	client, err := NewGeminiClient(context.Background(), "test-key", &server.URL)
	if err != nil {
		t.Fatal(err)
	}
	model, language, userContext, effort := "gemini-3.5-flash", "english", "", ""
	quiet, maxLength := true, 72
	return NewGeminiService().GenerateCommitMessage(
		client,
		context.Background(),
		&PreCommitData{Diff: "diff"},
		&CommitOptions{
			Quiet:           &quiet,
			Model:           &model,
			Language:        &language,
			UserContext:     &userContext,
			ReasoningEffort: &effort,
			MaxLength:       &maxLength,
		},
	)
}

func TestGenerateCommitMessageReadsAllTextParts(t *testing.T) {
	cases := map[string]string{
		"single part":         `[{"text":"feat: add parser"}]`,
		"thought first":       `[{"text":"Let me look at the diff.","thought":true},{"text":"feat: add parser"}]`,
		"empty part first":    `[{"text":"","thoughtSignature":"c2ln"},{"text":"feat: add parser"}]`,
		"answer in two parts": `[{"text":"feat: "},{"text":"add parser"}]`,
	}
	for name, parts := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := generateFrom(t, http.StatusOK,
				`{"candidates":[{"content":{"role":"model","parts":`+parts+`},"finishReason":"STOP"}]}`)
			if err != nil {
				t.Fatal(err)
			}
			if got != "feat: add parser" {
				t.Fatalf("got %q", got)
			}
		})
	}
}

func TestGenerateCommitMessageReportsTheCause(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{
			name:   "api error",
			status: http.StatusBadRequest,
			body:   `{"error":{"code":400,"message":"Thinking level is not supported for this model.","status":"INVALID_ARGUMENT"}}`,
			want:   "Thinking level is not supported for this model.",
		},
		{
			name:   "no text",
			status: http.StatusOK,
			body:   `{"candidates":[{"content":{"role":"model"},"finishReason":"MAX_TOKENS"}]}`,
			want:   "finish reason: MAX_TOKENS",
		},
		{
			name:   "blocked prompt",
			status: http.StatusOK,
			body:   `{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"}}`,
			want:   "prompt blocked: PROHIBITED_CONTENT",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := generateFrom(t, tc.status, tc.body)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "gemini-3.5-flash") {
				t.Fatalf("got %q, want the model and %q", err, tc.want)
			}
		})
	}
}
