package coveui

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cove/internal/agent"
)

type capturePromptRunner struct {
	prompts chan string
}

func newCapturePromptRunner() *capturePromptRunner {
	return &capturePromptRunner{prompts: make(chan string, 4)}
}

func (r *capturePromptRunner) Start(_ context.Context, req agent.RunRequest, emit func(agent.Event)) (*agent.RunHandle, error) {
	r.prompts <- req.Prompt
	done := make(chan struct{})
	close(done)
	if emit != nil {
		emit(agent.Event{Kind: agent.EventDone})
	}
	return agent.NewRunHandle(func() {}, done), nil
}

func syntheticMultiQuestionText() string {
	return strings.Join([]string{
		"已检查仓库中的 `locales` 配置（当前仅包含 `zh-CN`）。",
		"",
		"为了避免过度改造或漏掉你真正需要的语种，请先确认以下 3 个问题：需要新增哪些语言？（如需自定义组合，可在“其他”里直接列出）",
		"",
		"- [1] (Recommended) 亚洲 + 欧美主流 6 语种：繁體中文 (zh-TW)、日本語 (ja)、한국어 (ko)、Español (es)、Français (fr)、Deutsch (de)",
		"- [2] 东亚核心 3 语种：繁體中文 (zh-TW)、日本語 (ja)、한국어 (ko)",
		"- [3] 全球扩展 8 语种：zh-TW、ja、ko、es、fr、de、Português (pt)、Русский (ru)",
		"",
		"希望本次多语言覆盖到什么范围？",
		"",
		"- [1] (Recommended) 完整全站 UI + 路由 + SEO（主站全部文案、语言切换器、sitemap/hreflang）；后台管理页暂回退英文",
		"- [2] 仅扩展架构 + 前台公开页面核心文案",
		"- [3] 全量覆盖：主站 UI + 路由 + SEO + 后台 + 文档站",
		"",
		"URL 路径与语言切换策略是否沿用现有规范？",
		"",
		"- [1] (Recommended) 沿用现状：zh-CN 保持无前缀 (/)，新增语种统一使用 /<locale>/* 前缀",
		"- [2] 保持 zh-CN 无前缀、/<locale>/* 前缀，同时开启首次访问自动识别/Cookie 记忆",
	}, "\n")
}

func TestQuestionCardRenderAndSubmitFlow(t *testing.T) {
	for _, tc := range []struct {
		name      string
		dark      bool
		locale    string
		useRecLbl string
		submitLbl string
		otherLbl  string
	}{
		{
			name:      "dark-zh",
			dark:      true,
			locale:    "zh-Hans",
			useRecLbl: "选用推荐项",
			submitLbl: "提交回答",
			otherLbl:  "其他",
		},
		{
			name:      "light-en",
			dark:      false,
			locale:    "en",
			useRecLbl: "Use recommended",
			submitLbl: "Submit answers",
			otherLbl:  "Other",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app, tester := newHeadlessApp(tc.dark, tc.locale)
			runner := newCapturePromptRunner()
			app.Runner = runner
			app.ShowDiff = false

			th := app.activeThread()
			th.IsDemo = false
			th.Provider = ProviderAntigravity
			th.Status = StatusReady
			app.CLIStatus = map[agent.Provider]agent.CLIStatus{
				agent.ProviderAntigravity: {
					Provider:  agent.ProviderAntigravity,
					Binary:    "agy",
					Installed: true,
					Path:      "/usr/local/bin/agy",
				},
			}
			msg := &Message{
				ID:   "q-turn-1",
				Text: syntheticMultiQuestionText(),
			}
			th.Messages = []*Message{msg}
			app.Sync()
			tester.Frame()

			if msg.Questions == nil || len(msg.Questions.Questions) != 3 {
				t.Fatalf("expected 3 parsed questions, got %+v", msg.Questions)
			}
			if !tester.HasText("需要新增哪些语言？") {
				t.Fatalf("expected first question heading rendered inside Question Card")
			}
			if tester.HasText("[1] (Recommended)") {
				t.Fatalf("expected raw '[1] (Recommended)' markdown text to be replaced by Question Card")
			}

			// Select an option near the bottom of the card (guaranteed inside the
			// bottom-pinned scroll viewport across macOS and Linux font metrics),
			// then click "Use recommended" to fill all 3 questions.
			if err := tester.Click("2. 保持 zh-CN 无前缀、/<locale>/* 前缀，同时开启首次访问自动识别/Cookie 记忆"); err != nil {
				t.Fatalf("click option 2: %v", err)
			}
			if got := msg.Questions.answeredCount(); got != 1 {
				t.Fatalf("answeredCount after click = %d, want 1", got)
			}

			if err := tester.Click(tc.useRecLbl); err != nil {
				t.Fatalf("click %q: %v", tc.useRecLbl, err)
			}
			if got := msg.Questions.answeredCount(); got != 3 {
				t.Fatalf("answeredCount after Use recommended = %d, want 3", got)
			}
			tester.Advance(220 * time.Millisecond)

			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "cove-question-card-"+tc.name+".png"), tester.Image())
			}

			// Switch question 1 to custom "Other" text before submitting.
			msg.Questions.toggleOther(0)
			msg.Questions.Answers[0].OtherText = "只加 zh-TW 和 ja"
			msg.Questions.Answers[0].ensureOtherSig().Set("只加 zh-TW 和 ja")
			msg.Questions.bump()
			tester.Frame()

			if err := tester.Click(tc.submitLbl); err != nil {
				t.Fatalf("click %q: %v", tc.submitLbl, err)
			}
			var sent string
			select {
			case sent = <-runner.prompts:
			case <-time.After(2 * time.Second):
				t.Fatalf("timed out waiting for submitted question prompt")
			}
			tester.Frame()

			if !msg.Questions.Submitted {
				t.Fatalf("expected QuestionCardState.Submitted = true")
			}
			if !strings.Contains(sent, tc.otherLbl+": 只加 zh-TW 和 ja") {
				t.Fatalf("expected custom Other answer in reply, got:\n%s", sent)
			}
			if !strings.Contains(sent, "[1] 完整全站 UI") || !strings.Contains(sent, "[1] 沿用现状") {
				t.Fatalf("expected recommended selections in reply, got:\n%s", sent)
			}
			if dir := os.Getenv("COVE_SCREENSHOT_DIR"); dir != "" {
				savePNG(t, filepath.Join(dir, "cove-question-card-submitted-"+tc.name+".png"), tester.Image())
			}
		})
	}
}

func TestQuestionCardSplitPaneUniqueKeys(t *testing.T) {
	app, tester := newHeadlessApp(true, "zh-Hans")
	th := app.activeThread()
	th.Messages = []*Message{
		{ID: "q-split-1", Text: syntheticMultiQuestionText()},
	}
	// Open a second split pane displaying the exact same thread simultaneously.
	app.Panes = append(app.Panes, &ChatPane{
		ID: "pane-2",
		Tabs: []*ChatTab{
			{ID: "tab-split-2", ThreadID: th.ID},
		},
		ActiveTab: 0,
	})
	app.Sync()
	tester.Frame()
}
