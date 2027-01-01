package oaichat

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeCacheReadAcrossResponseModes(t *testing.T) {
	upstream := dto.Usage{
		PromptTokens: 111860, CompletionTokens: 1358, TotalTokens: 113218,
		PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 105709},
	}
	original := upstream
	plain := ResponseOpenAI2Claude(&dto.OpenAITextResponse{Usage: upstream}, nil)
	info := &convmeta.Values{SendResponseCount: 2}
	stream := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{Usage: &upstream}, info)
	require.Len(t, stream, 2)
	require.Equal(t, "message_delta", stream[0].Type)
	tail := FinalizeStreamResponseOpenAI2Claude(&convmeta.Values{ClaudeConvertInfo: &convmeta.ClaudeConvertInfo{Usage: &upstream}})
	require.Len(t, tail, 2)
	for _, result := range []*dto.ClaudeResponse{plain, stream[0], tail[0]} {
		got := result.Usage
		require.NotNil(t, got)
		assert.Equal(t, 6151, got.InputTokens)
		assert.Equal(t, 105709, got.CacheReadInputTokens)
		assert.Equal(t, 111860, got.InputTokens+got.CacheReadInputTokens+got.CacheCreationInputTokens)
		assert.Equal(t, 1358, got.OutputTokens)
		require.NotNil(t, got.BillingUsage)
		assert.Equal(t, &original, got.BillingUsage.OpenAIUsage)
	}
	assert.Equal(t, original, upstream)
}

func TestClaudeCacheInputAccounting(t *testing.T) {
	tests := []struct {
		name  string
		usage dto.Usage
		want  int
	}{
		{"fully cached", dto.Usage{PromptTokens: 20, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 20}}, 0},
		{"cached count exceeds total", dto.Usage{PromptTokens: 20, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 40}}, 0},
		{"read and write", dto.Usage{PromptTokens: 20, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 8, CacheWriteTokens: 4}}, 8},
		{"same write count in both fields", dto.Usage{PromptTokens: 20, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 8, CacheWriteTokens: 4, CachedCreationTokens: 4}}, 8},
		{"write only in compatible field", dto.Usage{PromptTokens: 20, UsageSemantic: "openai", PromptTokensDetails: dto.InputTokenDetails{CachedCreationTokens: 4}}, 16},
		{"already excludes cache", dto.Usage{PromptTokens: 20, UsageSemantic: "anthropic", PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 8, CachedCreationTokens: 4}}, 20},
		{"native Claude source", dto.Usage{PromptTokens: 20, UsageSource: dto.BillingUsageSourceClaudeMessages, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 8}}, 20},
		{"chat source", dto.Usage{PromptTokens: 20, UsageSource: dto.BillingUsageSourceOAIChat, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 8}}, 12},
		{"legacy Claude split", dto.Usage{PromptTokens: 20, ClaudeCacheCreation5mTokens: 4, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 8, CachedCreationTokens: 4}}, 20},
		{"mapped to inclusive usage", dto.Usage{PromptTokens: 20, UsageSource: "anthropic", UsageSemantic: "openai", ClaudeCacheCreation5mTokens: 4, PromptTokensDetails: dto.InputTokenDetails{CachedTokens: 8, CachedCreationTokens: 4}}, 8},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := buildClaudeUsageFromOpenAIUsage(&tt.usage)
			require.NotNil(t, got)
			assert.Equal(t, tt.want, got.InputTokens)
			assert.Equal(t, tt.usage.PromptTokensDetails.CachedTokens, got.CacheReadInputTokens)
			assert.Equal(t, tt.usage.PromptTokensDetails.CacheCreationTokensTotal(), got.CacheCreationInputTokens)
		})
	}
}
