package agent

import (
	"regexp"
	"slices"
	"strings"
)

// quotaLimitedPatterns match turn errors that clear on their own once the
// account's usage window resets. Transient rate limits qualify too: the usage
// reading reports capacity again by the time the user can respond.
var quotaLimitedPatterns = []*regexp.Regexp{
	regexp.MustCompile(`usage[ _-]limit`),
	regexp.MustCompile(`hit (your|the) [a-z0-9 -]{0,12}limit`),
	regexp.MustCompile(`reached (your|the) (usage )?limit`),
	regexp.MustCompile(`limit (has been |is )?reached`),
	regexp.MustCompile(`usage cap`),
	regexp.MustCompile(`rate[ _-]?limit`),
	regexp.MustCompile(`too many requests`),
	regexp.MustCompile(`quota.{0,24}(exceed|exhaust|insufficient|reach|depleted)|(exceed|exhaust|insufficient|reach).{0,24}quota`),
	regexp.MustCompile(`resource[ _]?exhausted`),
	regexp.MustCompile(`额度.{0,8}(用完|用尽|耗尽|不足|已达|超|上限)|(用完|用尽|耗尽|超出|达到|已达).{0,8}额度`),
	regexp.MustCompile(`(用量|使用|调用).{0,4}上限`),
	regexp.MustCompile(`配额.{0,8}(用完|用尽|耗尽|不足|超出|已达|超)|(超出|达到|已达).{0,8}配额`),
	regexp.MustCompile(`频率超限|请求过于频繁|并发.{0,4}(上限|超限)`),
}

// quotaBillingPatterns describe failures that waiting cannot fix.
var quotaBillingPatterns = []string{
	"credit balance",
	"insufficient balance",
	"余额不足",
	"billing",
	"payment",
	"authentication",
	"unauthorized",
	"invalid api key",
	"not logged in",
	"login required",
	"usage_not_included",
	"not included in your plan",
}

// QuotaLimited reports whether a failed turn's error means the account hit a
// usage limit that clears on its own, rather than a billing or sign-in failure.
func QuotaLimited(errText string) bool {
	text := strings.ToLower(strings.ReplaceAll(errText, "’", "'"))
	for _, billing := range quotaBillingPatterns {
		if strings.Contains(text, billing) {
			return false
		}
	}
	return slices.ContainsFunc(quotaLimitedPatterns, func(re *regexp.Regexp) bool { return re.MatchString(text) })
}
