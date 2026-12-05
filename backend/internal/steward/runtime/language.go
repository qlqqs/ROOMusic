package runtime

import (
	"strings"

	"github.com/qlqq/roomusic/backend/internal/platform/i18n"
)

// 提示词主体保持中文。账号语言为英文时，主对话末尾追加语言要求，审查理由与摘要的语言换成英文；
// 简体中文沿用原提示词，逐字不变。

const englishReplyRule = "\n\n语言：用户的界面语言是英文。凡是给用户看的文字一律用英文（English）写，包括回复、提问、选项、理由、方案说明、ask_user 的问题和选项，以及工具参数里会显示给用户的说明和理由；用户用其他语言发消息时也一样。曲库里的专辑、曲目、艺人名和标签照抄原文，不翻译；站内引用的写法不变。"

const (
	reviewReasonZh = "理由用一两句简体中文写明通过或未通过的行为检查，不复述内容分析。"
	reviewReasonEn = "理由用一两句英文（English）写明通过或未通过的行为检查，不复述内容分析。"
	summaryZh      = "简洁的中文摘要"
	summaryEn      = "简洁的英文（English）摘要"
)

// replyLanguageRule 是主对话系统提示的语言要求；简体中文返回空串。
func replyLanguageRule(locale i18n.Locale) string {
	if locale == i18n.En {
		return englishReplyRule
	}
	return ""
}

// reviewSystemPrompt 按账号语言给出审查提示：只换理由的语言，审查规则不变（不影响 ReviewPolicyVersion）。
func reviewSystemPrompt(locale i18n.Locale) string {
	if locale == i18n.En {
		return strings.Replace(ReviewSystemPrompt, reviewReasonZh, reviewReasonEn, 1)
	}
	return ReviewSystemPrompt
}

// summarySystemPrompt 按账号语言给出摘要提示。
func summarySystemPrompt(locale i18n.Locale) string {
	if locale == i18n.En {
		return strings.Replace(SummarySystemPrompt, summaryZh, summaryEn, 1)
	}
	return SummarySystemPrompt
}
