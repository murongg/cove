package coveui

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func TestAbbreviatePlatformWebURLs(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		want     string
		ok       bool
		wantIcon bool
	}{
		// Linear
		{
			name:     "linear issue with slug",
			raw:      "https://linear.app/acme/issue/ENG-142/fix-rate-limiter-race",
			want:     "acme/ENG-142",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "linear issue lowercase key normalized",
			raw:      "https://linear.app/acme/issue/eng-7",
			want:     "acme/ENG-7",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "linear project strips trailing hex suffix",
			raw:      "https://linear.app/acme/project/api-gateway-v2-a1b2c3d4e5f6/overview",
			want:     "acme/project/api-gateway-v2",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "linear document strips trailing hex suffix",
			raw:      "https://linear.app/acme/document/auth-rfc-a1b2c3d4e5f6",
			want:     "acme/doc/auth-rfc",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "linear team board",
			raw:      "https://linear.app/acme/team/ENG/active",
			want:     "acme/team/ENG",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "linear marketing page ignored",
			raw:      "https://linear.app/pricing",
			want:     "",
			ok:       false,
			wantIcon: false,
		},

		// Jira
		{
			name:     "jira browse issue",
			raw:      "https://acme.atlassian.net/browse/PROJ-456?focusedCommentId=99",
			want:     "acme/PROJ-456",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "jira board with selectedIssue query",
			raw:      "https://acme.atlassian.net/jira/software/projects/PROJ/boards/12?selectedIssue=PROJ-789",
			want:     "acme/PROJ-789",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "jira board without selectedIssue",
			raw:      "https://acme.atlassian.net/jira/software/projects/PROJ/boards/12",
			want:     "acme/PROJ/board-12",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "atlassian reserved subdomain ignored",
			raw:      "https://id.atlassian.net/browse/PROJ-456",
			want:     "",
			ok:       false,
			wantIcon: false,
		},

		// Confluence
		{
			name:     "confluence page with title",
			raw:      "https://acme.atlassian.net/wiki/spaces/ENG/pages/123456789/Auth+Design+Doc",
			want:     "acme/ENG/Auth Design Doc",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "confluence page without title",
			raw:      "https://acme.atlassian.net/wiki/spaces/ENG/pages/123456789",
			want:     "acme/ENG/page-123456789",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "confluence short share link",
			raw:      "https://acme.atlassian.net/wiki/x/AbCdEf",
			want:     "acme/wiki/AbCdEf",
			ok:       true,
			wantIcon: true,
		},

		// Notion
		{
			name:     "notion workspace page with title and 32-hex id",
			raw:      "https://www.notion.so/acme/Auth-Flow-RFC-a1b2c3d4e5f64789a01234567890abcd?pvs=4",
			want:     "acme/Auth Flow RFC",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "notion root page with CJK percent-encoded title",
			raw:      "https://www.notion.so/%E6%9E%B6%E6%9E%84%E8%AE%BE%E8%AE%A1-a1b2c3d4e5f64789a01234567890abcd",
			want:     "notion/架构设计",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "notion site pure hex page id",
			raw:      "https://acme.notion.site/a1b2c3d4e5f64789a01234567890abcd",
			want:     "acme/a1b2c3d4e5f6…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "notion marketing page ignored",
			raw:      "https://www.notion.so/pricing",
			want:     "",
			ok:       false,
			wantIcon: false,
		},

		// Figma
		{
			name:     "figma design file with title and node id",
			raw:      "https://www.figma.com/design/AbCdEfGhIjKlMnOpQrStUv/Cove-UI-Kit?node-id=12-345&t=abc",
			want:     "design/Cove UI Kit#12:345",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "figma board with title",
			raw:      "https://figma.com/board/AbCdEfGhIjKlMnOpQrStUv/System-Architecture",
			want:     "board/System Architecture",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "figma file without title falls back to key",
			raw:      "https://www.figma.com/file/AbCdEfGhIjKlMnOpQrStUv",
			want:     "file/AbCdEfGhIjKl…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "figma marketing page ignored",
			raw:      "https://www.figma.com/pricing",
			want:     "",
			ok:       false,
			wantIcon: false,
		},

		// Sentry
		{
			name:     "sentry subdomain issue",
			raw:      "https://acme.sentry.io/issues/5432198765/?project=123&query=is%3Aunresolved",
			want:     "acme/issues/5432198765",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "sentry org route issue",
			raw:      "https://sentry.io/organizations/acme/issues/5432198765/",
			want:     "acme/issues/5432198765",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "sentry docs subdomain ignored",
			raw:      "https://docs.sentry.io/platforms/go/",
			want:     "",
			ok:       false,
			wantIcon: false,
		},

		// Google Workspace
		{
			name:     "google docs",
			raw:      "https://docs.google.com/document/d/1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms/edit#heading=h.abc",
			want:     "docs/1BxiMVs0XRA5…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "google sheets with account prefix",
			raw:      "https://docs.google.com/spreadsheets/u/1/d/1BxiMVs0XRA5nFMdKvBd/edit?gid=0#gid=0",
			want:     "sheets/1BxiMVs0XRA5…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "google slides",
			raw:      "https://docs.google.com/presentation/d/1BxiMVs0XRA5nFMdKvBd/edit",
			want:     "slides/1BxiMVs0XRA5…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "google forms public view",
			raw:      "https://docs.google.com/forms/d/e/1FAIpQLSeAbCdEfGhIjKlMnOpQrStUv/viewform",
			want:     "forms/1FAIpQLSeAbC…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "google drive folder",
			raw:      "https://drive.google.com/drive/u/0/folders/1aBcDeFgHiJkLmNoPqRsTuVwXyZ",
			want:     "drive/folder/1aBcDeFgHiJk…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "google drive file",
			raw:      "https://drive.google.com/file/d/1aBcDeFgHiJkLmNoPqRsTuVwXyZ/view?usp=sharing",
			want:     "drive/1aBcDeFgHiJk…",
			ok:       true,
			wantIcon: true,
		},

		// Yuque
		{
			name:     "yuque doc",
			raw:      "https://www.yuque.com/acme/backend/auth-design?singleDoc#",
			want:     "acme/backend/auth-design",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "yuque subdomain doc",
			raw:      "https://acme.yuque.com/team/docs/release-guide",
			want:     "acme/team/docs/release-guide",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "yuque subdomain matching namespace avoids duplication",
			raw:      "https://acme.yuque.com/acme/docs/release-guide",
			want:     "acme/docs/release-guide",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "yuque numeric short doc link",
			raw:      "https://www.yuque.com/go/doc/98765432",
			want:     "yuque/doc/98765432",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "yuque reserved route ignored",
			raw:      "https://www.yuque.com/pricing",
			want:     "",
			ok:       false,
			wantIcon: false,
		},

		// Tencent Docs
		{
			name:     "tencent doc",
			raw:      "https://docs.qq.com/doc/DUnJ1234567890abcdef?tab=BB08J2",
			want:     "docs.qq/doc/DUnJ12345678…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "tencent sheet",
			raw:      "https://docs.qq.com/sheet/DUnJ1234567890abcdef",
			want:     "docs.qq/sheet/DUnJ12345678…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "tencent smart doc aio",
			raw:      "https://docs.qq.com/aio/DUnJ1234567890abcdef",
			want:     "docs.qq/aio/DUnJ12345678…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "tencent form page",
			raw:      "https://docs.qq.com/form/page/DUnJ1234567890abcdef",
			want:     "docs.qq/form/DUnJ12345678…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "tencent docs home ignored",
			raw:      "https://docs.qq.com/desktop/",
			want:     "",
			ok:       false,
			wantIcon: false,
		},

		// DingTalk Docs
		{
			name:     "dingtalk alidocs node",
			raw:      "https://alidocs.dingtalk.com/i/nodes/EpGBa2Lm8aZxe5q1AbCdEf?utm_scene=team_space",
			want:     "dingtalk/EpGBa2Lm8aZx…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "dingtalk docs short p route",
			raw:      "https://docs.dingtalk.com/i/p/EpGBa2Lm8aZxe5q1AbCdEf",
			want:     "dingtalk/EpGBa2Lm8aZx…",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "dingtalk space",
			raw:      "https://alidocs.dingtalk.com/i/spaces/SpAcE1234567890abcdef/overview",
			want:     "dingtalk/space/SpAcE1234567…",
			ok:       true,
			wantIcon: true,
		},

		// Bitbucket
		{
			name:     "bitbucket pull request",
			raw:      "https://bitbucket.org/acme/demo/pull-requests/19",
			want:     "acme/demo#19",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "bitbucket commit",
			raw:      "https://bitbucket.org/acme/demo/commits/abcdef1234567890",
			want:     "acme/demo@abcdef1",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "bitbucket source path",
			raw:      "https://bitbucket.org/acme/demo/src/main/internal/api/handler.go#lines-42",
			want:     "acme/demo/…/api/handler.go#lines-42",
			ok:       true,
			wantIcon: true,
		},

		// Gitee
		{
			name:     "gitee pull request",
			raw:      "https://gitee.com/acme/demo/pulls/23",
			want:     "acme/demo!23",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "gitee issue alphanumeric id",
			raw:      "https://gitee.com/acme/demo/issues/I9ABCD",
			want:     "acme/demo#I9ABCD",
			ok:       true,
			wantIcon: true,
		},
		{
			name:     "gitee commit",
			raw:      "https://gitee.com/acme/demo/commit/1234567890abcdef",
			want:     "acme/demo@1234567",
			ok:       true,
			wantIcon: true,
		},
	}

	app := NewApp()
	app.DisableLiveTerminal()
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := abbreviatePlatformWebURL(tc.raw)
			if ok != tc.ok || got != tc.want {
				t.Fatalf("abbreviatePlatformWebURL(%q) = (%q, %v), want (%q, %v)", tc.raw, got, ok, tc.want, tc.ok)
			}
			gotIcon := app.webLinkIconSVG(tc.raw) != nil
			if gotIcon != tc.wantIcon {
				t.Fatalf("webLinkIconSVG(%q) != nil is %v, want %v", tc.raw, gotIcon, tc.wantIcon)
			}
			if tc.ok {
				webGot, webOK := abbreviateWebURL(tc.raw)
				if !webOK || webGot != tc.want {
					t.Fatalf("abbreviateWebURL(%q) = (%q, %v), want (%q, true)", tc.raw, webGot, webOK, tc.want)
				}
			}
		})
	}
}

func TestPlatformLinksRenderWithIconsAndMenus(t *testing.T) {
	urls := []struct {
		label string
		raw   string
		short string
	}{
		{"Linear", "https://linear.app/acme/issue/ENG-142/fix-rate-limiter", "acme/ENG-142"},
		{"Jira", "https://acme.atlassian.net/browse/PROJ-456", "acme/PROJ-456"},
		{"Confluence", "https://acme.atlassian.net/wiki/spaces/ENG/pages/123456789/Auth+Design", "acme/ENG/Auth Design"},
		{"Notion", "https://www.notion.so/acme/Auth-Flow-RFC-a1b2c3d4e5f64789a01234567890abcd?pvs=4", "acme/Auth Flow RFC"},
		{"Figma", "https://www.figma.com/design/AbCdEfGhIjKlMnOpQrStUv/Cove-UI-Kit?node-id=12-345", "design/Cove UI Kit#12:345"},
		{"Sentry", "https://acme.sentry.io/issues/5432198765/?project=123", "acme/issues/5432198765"},
		{"Google Docs", "https://docs.google.com/document/d/1BxiMVs0XRA5nFMdKvBdBZjgmUUqptlbs74OgvE2upms/edit", "docs/1BxiMVs0XRA5…"},
		{"语雀", "https://www.yuque.com/acme/backend/auth-design", "acme/backend/auth-design"},
		{"腾讯文档", "https://docs.qq.com/doc/DUnJ1234567890abcdef", "docs.qq/doc/DUnJ12345678…"},
		{"钉钉文档", "https://alidocs.dingtalk.com/i/nodes/EpGBa2Lm8aZxe5q1AbCdEf", "dingtalk/EpGBa2Lm8aZx…"},
		{"Bitbucket", "https://bitbucket.org/acme/demo/pull-requests/19", "acme/demo#19"},
		{"Gitee", "https://gitee.com/acme/demo/pulls/23", "acme/demo!23"},
	}

	var md strings.Builder
	md.WriteString("已整理本次需求涉及的外部协作链接：\n\n")
	for _, u := range urls {
		md.WriteString("- **")
		md.WriteString(u.label)
		md.WriteString("**: ")
		md.WriteString(u.raw)
		md.WriteString("\n")
	}

	for _, mode := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		app, tester := newHeadlessApp(mode.dark, "zh-Hans")
		app.ShowDiff = false

		var opened []string
		app.openURLFunc = func(u string) { opened = append(opened, u) }

		painted := map[string]ui.Rect{}
		baseIcon := app.MarkdownOpts.LinkIcon
		if baseIcon == nil {
			baseIcon = app.markdownLinkIcon
		}
		app.MarkdownOpts.LinkIcon = func(dest string, size float32) (markdown.InlineObject, bool) {
			obj, ok := baseIcon(dest, size)
			if !ok {
				return obj, false
			}
			orig := obj.Draw
			obj.Draw = func(p *ui.Painter, r ui.Rect) {
				painted[dest] = r
				orig(p, r)
			}
			return obj, true
		}

		th := app.activeThread()
		th.Messages = []*Message{
			{ID: "u1", IsUser: true, Text: "请结合 " + urls[0].raw + " 和 " + urls[4].raw + " 实现"},
			{ID: "a1", IsUser: false, Text: md.String()},
		}
		app.markChat()
		tester.Frame()

		for _, u := range urls {
			want := "\uFFFC\u2060" + u.short
			if !tester.HasText(want) {
				t.Fatalf("%s: missing rendered %s link %q in %q", mode.name, u.label, want, tester.Texts())
			}
			if painted[u.raw].W <= 0 {
				t.Fatalf("%s: expected painted icon for %s (%q)", mode.name, u.label, u.raw)
			}
		}

		// Click and right-click verify full URL preservation on Linear and Notion links.
		tester.ClickAt(markdownIconCenter(app, painted[urls[0].raw]))
		if len(opened) != 1 || opened[0] != urls[0].raw {
			t.Fatalf("%s: clicking Linear icon opened %v, want [%q]", mode.name, opened, urls[0].raw)
		}
		tester.RightClickAt(markdownIconCenter(app, painted[urls[3].raw]))
		if !slices.Contains(tester.Menu(), "复制链接") {
			t.Fatalf("%s: expected Copy link menu for Notion, got %q", mode.name, tester.Menu())
		}
		if err := tester.ChooseMenuItem("复制链接"); err != nil {
			t.Fatalf("%s: choose Copy link for Notion: %v", mode.name, err)
		}
		if got := tester.Clipboard(); got != urls[3].raw {
			t.Fatalf("%s: Notion copied URL = %q, want %q", mode.name, got, urls[3].raw)
		}

		if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
			savePNG(t, filepath.Join(dir, "platform_links_"+mode.name+".png"), tester.Image())
		}
	}
}
