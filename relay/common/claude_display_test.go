package common

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeThinkingDisplay(t *testing.T) {
	for _, tc := range []struct {
		name     string
		thinking *dto.Thinking
		show     bool
	}{
		{"omitted", &dto.Thinking{Type: "adaptive", Display: "omitted"}, false},
		{"disabled", &dto.Thinking{Type: "disabled"}, false},
		{"updates", &dto.Thinking{Type: "adaptive", Display: "updates"}, true},
		{"default", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &RelayInfo{RelayFormat: types.RelayFormatClaude, Request: &dto.ClaudeRequest{Thinking: tc.thinking}, ChannelMeta: &ChannelMeta{UpstreamModelName: "kimi-k3.2-flash"}}
			var raw dto.OpenAITextResponse
			require.NoError(t, common.UnmarshalJsonStr(`{"choices":[{"message":{"content":"answer","reasoning_content":"private-marker"}}],"usage":{"prompt_tokens":7,"completion_tokens":5}}`, &raw))
			out := relayconvert.ResponseOpenAI2Claude(&raw, info)
			b, err := common.Marshal(out)
			require.NoError(t, err)
			assert.Equal(t, tc.show, strings.Contains(string(b), "private-marker"))
			assert.Contains(t, string(b), "answer")
			assert.Equal(t, 7, out.Usage.InputTokens)
			assert.Equal(t, 5, out.Usage.OutputTokens)
			assert.Equal(t, "private-marker", raw.Choices[0].Message.GetReasoningContent())

			var events []*dto.ClaudeResponse
			for _, wire := range []string{
				`{"choices":[{"delta":{"reasoning":"private-marker"}}]}`,
				`{"choices":[{"delta":{"reasoning_content":"private-marker","content":"answer"}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"t","function":{"name":"Read","arguments":"{}"}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":7,"completion_tokens":5}}`,
			} {
				var chunk dto.ChatCompletionsStreamResponse
				require.NoError(t, common.UnmarshalJsonStr(wire, &chunk))
				info.IncrSendResponseCount()
				events = append(events, relayconvert.StreamResponseOpenAI2Claude(&chunk, info)...)
			}
			data, err := common.Marshal(events)
			require.NoError(t, err)
			assert.Equal(t, tc.show, strings.Contains(string(data), "private-marker"))
			assert.Equal(t, tc.show, strings.Contains(string(data), "thinking_delta"))
			assert.Contains(t, string(data), "answer")
			assert.Contains(t, string(data), "Read")
			require.GreaterOrEqual(t, len(events), 3)
			assert.Equal(t, "message_stop", events[len(events)-1].Type)
			assert.Equal(t, 5, events[len(events)-2].Usage.OutputTokens)
		})
	}
}
