package agent

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAssistantMarkdown(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{`::codex-file-citation{artifact_kind="workbook" path='out/report.xlsx' sheet="Q1" range="A1:D8"}`, `[report.xlsx](out/report.xlsx)`},
		{`:codex-file-citation{path=notes.md purpose=output}`, `[notes.md](notes.md)`},
		{`:codex-file-citation{path="file:///demo/notes.md"}`, `[notes.md](file:///demo/notes.md)`},
		{`:codex-file-citation{path="https://example.test/report?q=1#sheet"}`, `[example.test](https://example.test/report?q=1#sheet)`},
		{`:codex-followup[Add **charts**]{prompt="try \"this\" }"}`, `Add **charts**`},
		{`::code-comment{title="Issue" body="Check this" file="a.go" start=4 end=6 priority=2}`, `> **\[P2\] Issue** [a.go:4-6](a.go#L4-L6) — Check this`},
		{`Done ::git-push{cwd="/demo" branch="demo"}`, "Done `git-push` demo"},
		{`::git-create-pr{cwd="/demo" branch="demo" url="https://example.test/pr/3"}`, "`git-create-pr` demo [example.test](https://example.test/pr/3)"},
		{`::git-stage{cwd="/demo"} ::git-commit{cwd="/demo"} ::git-create-branch{cwd="/demo" branch="a"}`, "`git-stage` `git-commit` `git-create-branch` a"},
		{"Done\n<oai-mem-citation>\n<citation_entries>example</citation_entries>\n</oai-mem-citation>", "Done\n"},
	} {
		if got := AssistantMarkdown(tc.raw, nil); got != tc.want {
			t.Errorf("%q => %q, want %q", tc.raw, got, tc.want)
		}
	}
	marker := `:codex-file-citation{path="demo.md"}`
	for _, raw := range []string{
		"`" + marker + "`", "```\n" + marker + "\n```", "[" + marker + "](other)", `\` + marker,
		`:codex-file-citation{path=x path=y}`, `:codex-followup[Test]{prompt="partial`, `::git-push{}`,
		`:codex-file-citation{path="data:text/plain,hi"}`, "`<oai-mem-citation>x</oai-mem-citation>`",
		`::git-push{cwd="/demo"}`, `::git-create-pr{cwd="/demo" branch="a" url="file:///demo/x"}`,
	} {
		if got := AssistantMarkdown(raw, nil); got != raw {
			t.Errorf("literal %q changed to %q", raw, got)
		}
	}
}

func TestACPMessageResources(t *testing.T) {
	const blocks = `[{"type":"text","text":"Done"},{"type":"resource_link","uri":"file:///demo/report.docx"},{"type":"resource_link","uri":"file:///demo/image.png"},{"type":"resource_link","uri":"javascript:alert(1)"}]`
	if got := strings.TrimSpace(acpMessageText(json.RawMessage(blocks), "")); got != "Done\n\n[report.docx](file:///demo/report.docx)" {
		t.Fatalf("mixed content: %q", got)
	}
	var replay acpReplayCollector
	for _, raw := range []string{`{"type":"resource_link","uri":"file:///demo/sample.pdf","name":"sample.pdf"}`, `{"type":"resource","resource":{"uri":"example:snippet","text":"sample text"}}`} {
		replay.handleParams("", json.RawMessage(`{"update":{"sessionUpdate":"agent_message_chunk","content":`+raw+`}}`))
	}
	turns := replay.build()
	if len(turns) != 1 || !strings.Contains(turns[0].Text, "[sample.pdf](file:///demo/sample.pdf)") || !strings.Contains(turns[0].Text, "sample text") {
		t.Fatalf("resource replay: %+v", turns)
	}
}

func TestACPEmbeddedDocumentStaysLiteral(t *testing.T) {
	var replay acpReplayCollector
	text := ":codex-file-citation{path=sample.md}\n```\n[more](other.md)"
	content, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	replay.handleParams("", json.RawMessage(`{"update":{"sessionUpdate":"agent_message_chunk","content":{"type":"resource","resource":{"uri":"example:doc","text":`+string(content)+`}}}}`))
	turns := replay.build()
	if len(turns) != 1 || !strings.Contains(AssistantMarkdown(turns[0].Text, nil), text) {
		t.Fatalf("document interpreted as markup: %+v", turns)
	}
}
