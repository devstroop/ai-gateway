package llm

import (
	"strings"
	"testing"
)

func TestTransformRequestBody(t *testing.T) {
	resolve := func(m string) string { return "upstream-" + m }

	tests := []struct {
		name            string
		input           string
		downstreamModel string
		wantContains    []string
		wantNotContains []string
	}{
		{
			name:            "basic model resolution",
			input:           `{"model":"test","messages":[{"role":"user","content":"hi"}]}`,
			downstreamModel: "test",
			wantContains:    []string{"\"model\":\"upstream-test\""},
		},
		{
			name:            "strip n field",
			input:           `{"model":"test","messages":[{"role":"user","content":"hi"}],"n":3}`,
			downstreamModel: "test",
			wantNotContains: []string{"\"n\""},
		},
		{
			name:            "normalize reasoning -> reasoning_content",
			input:           `{"model":"test","messages":[{"role":"assistant","reasoning":"think"}]}`,
			downstreamModel: "test",
			wantContains:    []string{"\"reasoning_content\":\"think\""},
			wantNotContains: []string{"\"reasoning\""},
		},
		{
			name:            "prefer existing reasoning_content over reasoning",
			input:           `{"model":"test","messages":[{"role":"assistant","reasoning_content":"keep","reasoning":"drop"}]}`,
			downstreamModel: "test",
			wantContains:    []string{"\"reasoning_content\":\"keep\""},
			wantNotContains: []string{"\"reasoning\""},
		},
		{
			name:            "inject reasoning_content for assistant without it",
			input:           `{"model":"test","messages":[{"role":"assistant","content":"hi"}]}`,
			downstreamModel: "test",
			wantContains:    []string{"\"reasoning_content\":\" \""},
		},
		{
			name:            "do not inject for user messages",
			input:           `{"model":"test","messages":[{"role":"user","content":"hi"}]}`,
			downstreamModel: "test",
			wantNotContains: []string{"\"reasoning_content\""},
		},
		{
			name:            "snap temperature 0.7 -> 0.6",
			input:           `{"model":"test","messages":[{"role":"user","content":"hi"}],"temperature":0.7}`,
			downstreamModel: "test",
			wantContains:    []string{"\"temperature\":0.6"},
		},
		{
			name:            "snap temperature 0.2 -> 0.0",
			input:           `{"model":"test","messages":[{"role":"user","content":"hi"}],"temperature":0.2}`,
			downstreamModel: "test",
			wantContains:    []string{"\"temperature\":0"},
		},
		{
			name:            "snap temperature 0.9 -> 1.0",
			input:           `{"model":"test","messages":[{"role":"user","content":"hi"}],"temperature":0.9}`,
			downstreamModel: "test",
			wantContains:    []string{"\"temperature\":1"},
		},
		{
			name:            "keep allowed temperature 0.6",
			input:           `{"model":"test","messages":[{"role":"user","content":"hi"}],"temperature":0.6}`,
			downstreamModel: "test",
			wantContains:    []string{"\"temperature\":0.6"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, err := TransformRequestBody(tc.input, tc.downstreamModel, resolve, TransformOptions{SnapTemperature: true, StripN: true})
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.wantContains {
				if !contains(out, want) {
					t.Errorf("output missing %q\nGot: %s", want, out)
				}
			}
			for _, notWant := range tc.wantNotContains {
				if contains(out, notWant) {
					t.Errorf("output should not contain %q\nGot: %s", notWant, out)
				}
			}
		})
	}
}

func TestTransformValue(t *testing.T) {
	resolve := func(m string) string { return "upstream-" + m }

	input := map[string]any{
		"model": "test",
		"messages": []any{
			map[string]any{"role": "assistant", "content": "hi"},
		},
		"n": 3,
	}
	TransformValue(input, "test", resolve, TransformOptions{SnapTemperature: true, StripN: true})

	if input["model"] != "upstream-test" {
		t.Errorf("model not resolved: %v", input["model"])
	}
	if _, ok := input["n"]; ok {
		t.Error("n field not stripped")
	}
	msgs := input["messages"].([]any)
	msg := msgs[0].(map[string]any)
	if msg["reasoning_content"] != " " {
		t.Errorf("reasoning_content not injected: %v", msg["reasoning_content"])
	}
}

func TestPostProcessResponse(t *testing.T) {
	tests := []struct {
		name            string
		input           string
		downstreamModel string
		wantContains    []string
		wantNotContains []string
	}{
		{
			name:            "rename reasoning_content -> reasoning",
			input:           `{"id":"c1","model":"upstream-m","choices":[{"message":{"role":"assistant","content":"hi","reasoning_content":"think"}}]}`,
			downstreamModel: "m",
			wantContains:    []string{"\"reasoning\":\"think\"", "\"model\":\"m\""},
			wantNotContains: []string{"\"reasoning_content\""},
		},
		{
			name:            "strip cost field",
			input:           `{"id":"c1","model":"upstream-m","cost":"0.01","choices":[]}`,
			downstreamModel: "m",
			wantNotContains: []string{"\"cost\""},
			wantContains:    []string{"\"model\":\"m\""},
		},
		{
			name:            "strip name and audio_content from message",
			input:           `{"id":"c1","model":"upstream-m","choices":[{"message":{"role":"assistant","name":"test","audio_content":"data","content":"hi"}}]}`,
			downstreamModel: "m",
			wantNotContains: []string{"\"name\"", "\"audio_content\""},
			wantContains:    []string{"\"content\":\"hi\""},
		},
		{
			name:            "strip think tags from content",
			input:           "{\"id\":\"c1\",\"model\":\"upstream-m\",\"choices\":[{\"message\":{\"role\":\"assistant\",\"content\":\"userquestionac\\nthinking\\n\\ndone\\nactual response\"}}]}",
			downstreamModel: "m",
			wantContains:    []string{"\"content\":\"actual response\""},
			wantNotContains: []string{"userquestionac", "done", "thinking"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, err := PostProcessResponse(tc.input, tc.downstreamModel)
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.wantContains {
				if !contains(out, want) {
					t.Errorf("output missing %q\nGot: %s", want, out)
				}
			}
			for _, notWant := range tc.wantNotContains {
				if contains(out, notWant) {
					t.Errorf("output should not contain %q\nGot: %s", notWant, out)
				}
			}
		})
	}
}

func TestSnapTemperature(t *testing.T) {
	tests := []struct {
		input    float64
		expected float64
	}{
		{0.7, 0.6},
		{0.9, 1.0},
		{0.2, 0.0},
		{1.5, 1.0},
		{0.6, 0.6},
		{0.0, 0.0},
		{0.3, 0.0},  // equidistant, ties to first (0.0)
		{-0.5, 0.0}, // negative snaps to 0.0
		{0.5, 0.6},  // closer to 0.6
	}

	for _, tc := range tests {
		val := map[string]any{"temperature": tc.input}
		snapTemperature(val, TransformOptions{SnapTemperature: true})
		if val["temperature"] != tc.expected {
			t.Errorf("snapTemperature(%v) = %v, want %v", tc.input, val["temperature"], tc.expected)
		}
	}
}

func TestOverrideModel(t *testing.T) {
	input := `{"id":"c1","model":"upstream-m","choices":[]}`
	out, err := overrideModel(input, "m")
	if err != nil {
		t.Fatal(err)
	}
	if !contains(out, `"model":"m"`) {
		t.Errorf("model not overridden: %s", out)
	}
}

func TestRenameReasoningContent(t *testing.T) {
	input := `{"choices":[{"message":{"reasoning_content":"think"}}]}`
	out, err := renameReasoningContent(input)
	if err != nil {
		t.Fatal(err)
	}
	if !contains(out, `"reasoning"`) {
		t.Errorf("reasoning_content not renamed: %s", out)
	}
	if contains(out, `"reasoning_content"`) {
		t.Errorf("reasoning_content still present: %s", out)
	}
}

func TestSanitizeResponse(t *testing.T) {
	input := `{"id":"c1","model":"m","cost":"0.01","choices":[{"message":{"role":"assistant","name":"test","audio_content":"data","content":"hi"}}]}`
	out, err := sanitizeResponse(input, "")
	if err != nil {
		t.Fatal(err)
	}
	if contains(out, "cost") {
		t.Errorf("cost not stripped: %s", out)
	}
	if contains(out, "name") {
		t.Errorf("name not stripped: %s", out)
	}
	if contains(out, "audio_content") {
		t.Errorf("audio_content not stripped: %s", out)
	}
	if !contains(out, `"content":"hi"`) {
		t.Errorf("content not preserved: %s", out)
	}
}

func TestStripThinkTags(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"userquestionac\nthinking\n\ndone\nactual response", "actual response"},
		{"userquestionac\nhello\n\ndone\nworld", "world"},
		{"no tags here", "no tags here"},
		{"userquestionac\nno close", "userquestionac\nno close"},
	}

	for _, tc := range tests {
		out, _ := stripThinkTags(tc.input)
		if out != tc.expected {
			t.Errorf("stripThinkTags(%q) = %q, want %q", tc.input, out, tc.expected)
		}
	}
}

func contains(s, substr string) bool {
	return strings.Contains(s, substr)
}
