package agent

import "testing"

func TestQuotaLimited(t *testing.T) {
	cases := []struct {
		name string
		err  string
		want bool
	}{
		{"claude usage limit", "You've hit your usage limit. To continue immediately, upgrade to Max: https://claude.ai/upgrade. Your limit resets at 3pm.", true},
		{"claude curly apostrophe", "You’ve hit your usage limit. Your limit resets at 3pm.", true},
		{"claude session limit", "You've hit your session limit. Try again at 3pm.", true},
		{"claude rate limit error", `rate_limit_error: This request would exceed your organization's rate limit of 50,000 input tokens per minute.`, true},
		{"codex usage limit", "You've hit your usage limit. To get more access to gpt-5, upgrade to Plus at https://chatgpt.com/upgrade.", true},
		{"codex limit reached", "The usage limit has been reached. Try again at 7pm.", true},
		{"codex rate limit", "Rate limit reached for gpt-5 in organization org-123. Please try again later.", true},
		{"codex usage_not_included", "usage_not_included: The model gpt-5-codex is not included in your plan.", false},
		{"anthropic credit balance", "Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits.", false},
		{"insufficient balance", "Insufficient balance for request", false},
		{"authentication", "authentication_error: invalid x-api-key", false},
		{"gemini resource exhausted", "Resource has been exhausted (e.g. check quota).", true},
		{"gemini grpc code", "RESOURCE_EXHAUSTED", true},
		{"opencode usage cap", "You've reached your usage cap for this model.", true},
		{"too many requests", "429 Too Many Requests", true},
		{"zcode plan exhausted", "您的 Coding Plan 额度已用尽，请等待额度重置", true},
		{"zcode window limit", "已达到本时段用量上限", true},
		{"zcode quota used up", "本周期配额已用完", true},
		{"zcode request rate", "请求过于频繁，请稍后重试", true},
		{"zcode model busy", "模型繁忙，请稍后重试或切换模型", false},
		{"balance in chinese", "余额不足，请前往控制台充值", false},
		{"exit status", "exit status 1", false},
		{"connection", "dial tcp 127.0.0.1:8080: connection refused", false},
		{"context window", "Input tokens and max_tokens exceed the context window limit", false},
		{"max tokens", "max turn requests reached", false},
		{"timeout", "The request timed out.", false},
		{"empty", "", false},
	}
	for _, tc := range cases {
		if got := QuotaLimited(tc.err); got != tc.want {
			t.Errorf("QuotaLimited(%q) = %v, want %v", tc.err, got, tc.want)
		}
	}
}
