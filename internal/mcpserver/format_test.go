package mcpserver

import (
	"strings"
	"testing"
)

const (
	testEnvelopeBody   = "body"
	testEnvelopeSource = "test"
)

func TestTextEnvelopeTruncatesWithHint(t *testing.T) {
	t.Parallel()

	items := []map[string]string{
		{"id": "1", testEnvelopeBody: strings.Repeat("a", 100)},
		{"id": "2", testEnvelopeBody: strings.Repeat("b", 100)},
		{"id": "3", testEnvelopeBody: strings.Repeat("c", 100)},
	}

	out := textEnvelope(items, PageInput{MaxTokens: 30}, envelopeOptions{
		Source:   testEnvelopeSource,
		ToolName: toolNameListCycles,
		NextArgs: map[string]any{"start_date": "2026-05-01", "end_date": "2026-05-02", "max_tokens": 30},
	})
	if !strings.Contains(out, "<is_truncated>true</is_truncated>") {
		t.Fatalf("expected truncation metadata:\n%s", out)
	}
	if !strings.Contains(out, "start_at=") {
		t.Fatalf("expected next-page hint:\n%s", out)
	}
	if !strings.Contains(out, "<next_call>"+toolNameListCycles+"(") {
		t.Fatalf("expected next_call:\n%s", out)
	}
	if !strings.Contains(out, "<source>"+testEnvelopeSource+"</source>") {
		t.Fatalf("expected source metadata:\n%s", out)
	}
}

func TestTextEnvelopeAlwaysAdvances(t *testing.T) {
	t.Parallel()

	items := []map[string]string{{"id": "1"}, {"id": "2"}}

	out := textEnvelope(items, PageInput{MaxTokens: 1}, envelopeOptions{})
	assertContainsAll(t, out, "id: \"1\"", "<displayed_items>1</displayed_items>", "<next_start_at>1</next_start_at>")

	out = textEnvelope(items, PageInput{StartAt: 1, MaxTokens: 1}, envelopeOptions{})
	assertContainsAll(t, out, "id: \"2\"", "<is_truncated>false</is_truncated>")
}

func TestTextEnvelopeUsesStartAt(t *testing.T) {
	t.Parallel()

	items := []map[string]string{
		{"id": "1"},
		{"id": "2"},
	}

	out := textEnvelope(items, PageInput{StartAt: 1, MaxTokens: 1000}, envelopeOptions{})
	if strings.Contains(out, "id: \"1\"") {
		t.Fatalf("unexpected first item:\n%s", out)
	}
	if !strings.Contains(out, "id: \"2\"") {
		t.Fatalf("missing second item:\n%s", out)
	}
}

func TestTextEnvelopeUsesYAMLBody(t *testing.T) {
	t.Parallel()

	out := textEnvelope([]map[string]string{{"id": "1"}}, PageInput{MaxTokens: 1000}, envelopeOptions{})
	if !strings.Contains(out, "<YAML_DATA>\n- id: \"1\"") {
		t.Fatalf("expected YAML body:\n%s", out)
	}
	if strings.Contains(out, `{"id"`) {
		t.Fatalf("body looks like JSON:\n%s", out)
	}
}
