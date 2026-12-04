package provider

import "encoding/json"

type openAICacheCount struct {
	value   int64
	present bool
}

func (c *openAICacheCount) UnmarshalJSON(data []byte) error {
	// 显式 null 也表示字段存在，按 0 处理。
	var value int64
	if err := json.Unmarshal(data, &value); err != nil {
		return err
	}
	*c = openAICacheCount{value: value, present: true}
	return nil
}

type openAICacheDetails struct {
	Cached        openAICacheCount `json:"cached_tokens"`
	CacheWrite    openAICacheCount `json:"cache_write_tokens"`
	CacheCreation openAICacheCount `json:"cache_creation_tokens"`
}

type openAICacheUsage struct {
	InputDetails       openAICacheDetails `json:"input_tokens_details"`
	PromptDetails      openAICacheDetails `json:"prompt_tokens_details"`
	CacheReadInput     openAICacheCount   `json:"cache_read_input_tokens"`
	CacheRead          openAICacheCount   `json:"cache_read_tokens"`
	Cached             openAICacheCount   `json:"cached_tokens"`
	CacheWrite         openAICacheCount   `json:"cache_write_tokens"`
	CacheCreationInput openAICacheCount   `json:"cache_creation_input_tokens"`
	CacheWriteInput    openAICacheCount   `json:"cache_write_input_tokens"`
	CacheCreation      openAICacheCount   `json:"cache_creation_tokens"`
}

func (u *openAICacheUsage) toUsage(input, output, reasoning *int64) *Usage {
	return &Usage{
		InputTokens:     input,
		OutputTokens:    output,
		ReasoningTokens: reasoning,
		CachedInputTokens: openAICacheTokens(
			[]openAICacheCount{u.InputDetails.Cached, u.PromptDetails.Cached},
			u.CacheReadInput, u.CacheRead, u.Cached,
		),
		CacheWriteTokens: openAICacheTokens(
			[]openAICacheCount{u.InputDetails.CacheWrite, u.PromptDetails.CacheWrite, u.InputDetails.CacheCreation, u.PromptDetails.CacheCreation},
			u.CacheWrite, u.CacheCreationInput, u.CacheWriteInput, u.CacheCreation,
		),
	}
}

func openAICacheTokens(details []openAICacheCount, topLevel ...openAICacheCount) *int64 {
	for _, count := range details {
		if count.present {
			value := max(count.value, 0)
			return &value
		}
	}
	var present bool
	for _, count := range topLevel {
		if count.value > 0 {
			return &count.value
		}
		present = present || count.present
	}
	if present {
		return new(int64)
	}
	return nil
}
