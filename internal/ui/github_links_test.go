package coveui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func TestAbbreviateGitHubURL(t *testing.T) {
	tests := []struct {
		name string
		raw  string
		want string
		ok   bool
	}{
		{
			name: "pull request",
			raw:  "https://github.com/acme/demo/pull/25",
			want: "acme/demo#25",
			ok:   true,
		},
		{
			name: "pull request files tab with fragment",
			raw:  "https://github.com/acme/demo/pull/25/files#diff-1234",
			want: "acme/demo#25",
			ok:   true,
		},
		{
			name: "issue with comment fragment",
			raw:  "https://github.com/acme/demo/issues/108#issuecomment-999",
			want: "acme/demo#108",
			ok:   true,
		},
		{
			name: "discussion",
			raw:  "https://github.com/acme/demo/discussions/7",
			want: "acme/demo#7",
			ok:   true,
		},
		{
			name: "commit full sha",
			raw:  "https://github.com/acme/demo/commit/db3dd8c1234567890abcdef1234567890abcdef1",
			want: "acme/demo@db3dd8c",
			ok:   true,
		},
		{
			name: "release tag",
			raw:  "https://github.com/acme/demo/releases/tag/v0.4.2",
			want: "acme/demo@v0.4.2",
			ok:   true,
		},
		{
			name: "compare",
			raw:  "https://github.com/acme/demo/compare/main...feat/coral-bay",
			want: "acme/demo@main...feat/coral-bay",
			ok:   true,
		},
		{
			name: "actions run",
			raw:  "https://github.com/acme/demo/actions/runs/987654321",
			want: "acme/demo#run-987654321",
			ok:   true,
		},
		{
			name: "blob with short path and line range",
			raw:  "https://github.com/acme/demo/blob/main/cmd/app.go#L12-L34",
			want: "acme/demo/cmd/app.go#L12-L34",
			ok:   true,
		},
		{
			name: "blob with deep path elides middle segments",
			raw:  "https://github.com/acme/demo/blob/main/internal/pkg/sub/ui/chat.go#L42",
			want: "acme/demo/…/ui/chat.go#L42",
			ok:   true,
		},
		{
			name: "repo root",
			raw:  "https://github.com/acme/demo",
			want: "acme/demo",
			ok:   true,
		},
		{
			name: "www host supported",
			raw:  "https://www.github.com/acme/demo/pull/9",
			want: "acme/demo#9",
			ok:   true,
		},
		{
			name: "reserved non-repo top-level route not shortened",
			raw:  "https://github.com/settings/tokens",
			want: "",
			ok:   false,
		},
		{
			name: "non-github url ignored",
			raw:  "https://example.com/acme/demo/pull/25",
			want: "",
			ok:   false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := abbreviateGitHubURL(tc.raw)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("abbreviateGitHubURL(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestFormatMarkdownGitHubLinks(t *testing.T) {
	src := strings.Join([]string{
		"- **PR**: https://github.com/acme/demo/pull/25",
		"- Angle: <https://github.com/acme/demo/issues/14>",
		"- Redundant: [https://github.com/acme/demo/commit/db3dd8c999999](https://github.com/acme/demo/commit/db3dd8c999999)",
		"- Custom label kept: [Review PR #25](https://github.com/acme/demo/pull/25)",
		"- Inline code untouched: `https://github.com/acme/demo/pull/25`",
		"- CJK punctuation: （https://github.com/acme/demo/pull/31）。",
		"",
		"| Kind | Link |",
		"| :--- | :--- |",
		"| PR | https://github.com/acme/demo/pull/99 |",
		"",
		"```",
		"https://github.com/acme/demo/pull/77",
		"```",
	}, "\n")

	got := formatMarkdownGitHubLinks(src)

	wantContains := []string{
		"- **PR**: [acme/demo#25](https://github.com/acme/demo/pull/25)",
		"- Angle: [acme/demo#14](https://github.com/acme/demo/issues/14)",
		"- Redundant: [acme/demo@db3dd8c](https://github.com/acme/demo/commit/db3dd8c999999)",
		"- Custom label kept: [Review PR #25](https://github.com/acme/demo/pull/25)",
		"- Inline code untouched: `https://github.com/acme/demo/pull/25`",
		"- CJK punctuation: （[acme/demo#31](https://github.com/acme/demo/pull/31)）。",
		"| PR | [acme/demo#99](https://github.com/acme/demo/pull/99) |",
		"```\nhttps://github.com/acme/demo/pull/77\n```",
	}
	for _, want := range wantContains {
		if !strings.Contains(got, want) {
			t.Errorf("formatted markdown missing %q\nfull output:\n%s", want, got)
		}
	}

	// Streaming guard: an autolink still touching EOF stays untouched until
	// a delimiter arrives or streaming completes.
	partial := "PR: https://github.com/acme/demo/pull/2"
	if s := formatMarkdownGitHubLinksOpts(partial, true); s != partial {
		t.Errorf("streaming trailing autolink = %q, want unchanged %q", s, partial)
	}
	if s := formatMarkdownGitHubLinksOpts(partial+"5\n", true); s != "PR: [acme/demo#25](https://github.com/acme/demo/pull/25)\n" {
		t.Errorf("streaming completed autolink = %q, want shortened link", s)
	}
	if s := formatMarkdownGitHubLinksOpts(partial+"5", false); s != "PR: [acme/demo#25](https://github.com/acme/demo/pull/25)" {
		t.Errorf("finalized autolink = %q, want shortened link", s)
	}
}

func TestGitHubLinkRendersIconAbbreviationAndOpensFullURL(t *testing.T) {
	rawURL := "https://github.com/acme/demo/pull/25"
	rawMsg := "已同步到最新的 `origin/main`（已包含无项目轻量对话与三分组侧边栏），并已提交 PR：\n\n" +
		"- **PR**: " + rawURL + "\n" +
		"- **Issue**: https://github.com/acme/demo/issues/42\n" +
		"- **Commit**: https://github.com/acme/demo/commit/db3dd8c1234567890\n" +
		"- **Custom**: [查看变更](https://github.com/acme/demo/pull/25/files)\n" +
		"- **分支**: `feat/coral-bay` (`db3dd8c`) → `main`\n"

	for _, mode := range []struct {
		name string
		dark bool
	}{
		{name: "dark", dark: true},
		{name: "light", dark: false},
	} {
		app, tester := newHeadlessApp(mode.dark, "zh-Hans")
		app.ShowDiff = false

		var opened []string
		app.openURLFunc = func(u string) {
			opened = append(opened, u)
		}

		// Wrap LinkIcon to capture the painted icon rect for rawURL so we can
		// verify the icon actually paints and clicking it opens the full URL.
		var prIconRect ui.Rect
		baseLinkIcon := app.MarkdownOpts.LinkIcon
		if baseLinkIcon == nil {
			baseLinkIcon = app.markdownLinkIcon
		}
		app.MarkdownOpts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
			obj, ok := baseLinkIcon(dest, size)
			if !ok || dest != rawURL {
				return obj, ok
			}
			origDraw := obj.Draw
			obj.Draw = func(p *ui.Painter, r ui.Rect) {
				prIconRect = r
				origDraw(p, r)
			}
			return obj, true
		}

		th := app.activeThread()
		th.Messages = []*Message{
			{ID: "u1", IsUser: true, Text: "请帮我提交 PR"},
			{ID: "a1", IsUser: false, Text: rawMsg},
		}
		app.markChat()
		tester.Frame()

		// Abbreviated link must be rendered with a leading inline LinkIcon (\uFFFC\u2060).
		wantRendered := "\uFFFC\u2060acme/demo#25"
		if !tester.HasText(wantRendered) {
			t.Fatalf("%s: expected GitHub link icon + abbreviation %q, got texts: %q", mode.name, wantRendered, tester.Texts())
		}
		if tester.HasText(rawURL) {
			t.Fatalf("%s: raw GitHub URL %q should be abbreviated in rendered view", mode.name, rawURL)
		}
		// Custom-labeled GitHub links keep their custom text while still gaining the GitHub icon.
		if !tester.HasText("\uFFFC\u2060查看变更") {
			t.Fatalf("%s: expected custom-labeled GitHub link to preserve label with icon, got texts: %q", mode.name, tester.Texts())
		}
		if prIconRect.W <= 0 || prIconRect.H <= 0 {
			t.Fatalf("%s: expected GitHub LinkIcon to paint non-empty rect, got %+v", mode.name, prIconRect)
		}

		// Clicking directly on the painted GitHub icon opens the full GitHub URL.
		opened = nil
		tester.ClickAt(ui.Point{X: prIconRect.X + prIconRect.W/2, Y: prIconRect.Y + prIconRect.H/2})
		if len(opened) != 1 || opened[0] != rawURL {
			t.Fatalf("%s: clicking GitHub link icon opened %v, want [%q]", mode.name, opened, rawURL)
		}

		// Clicking "Copy" must preserve the original unmodified Markdown text.
		if err := tester.Click("复制"); err != nil {
			t.Fatalf("%s: click copy button: %v", mode.name, err)
		}
		if got := tester.Clipboard(); got != rawMsg {
			t.Fatalf("%s: copy response clipboard = %q, want original rawMsg %q", mode.name, got, rawMsg)
		}

		if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
			savePNG(t, filepath.Join(dir, "github_links_"+mode.name+".png"), tester.Image())
		}
	}
}
