package service

import (
	"testing"

	"google.golang.org/genai"
)

func TestReasoningEffortToThinkingConfig(t *testing.T) {
	str := func(s string) *string { return &s }

	cases := []struct {
		name    string
		effort  *string
		want    genai.ThinkingLevel
		wantNil bool
		wantErr bool
	}{
		{name: "nil keeps model default", effort: nil, wantNil: true},
		{name: "empty keeps model default", effort: str(""), wantNil: true},
		{name: "low", effort: str("low"), want: genai.ThinkingLevelLow},
		{name: "medium", effort: str("medium"), want: genai.ThinkingLevelMedium},
		{name: "high", effort: str("high"), want: genai.ThinkingLevelHigh},
		{name: "minimal", effort: str("minimal"), want: genai.ThinkingLevelMinimal},
		{name: "case insensitive", effort: str(" HIGH "), want: genai.ThinkingLevelHigh},
		{name: "unknown value", effort: str("turbo"), wantErr: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := reasoningEffortToThinkingConfig(tc.effort)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got nil")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantNil {
				if got != nil {
					t.Fatalf("expected nil thinking config, got %+v", got)
				}
				return
			}
			if got == nil {
				t.Fatalf("expected thinking level %q, got nil", tc.want)
			}
			if got.ThinkingLevel != tc.want {
				t.Fatalf("expected thinking level %q, got %q", tc.want, got.ThinkingLevel)
			}
		})
	}
}
