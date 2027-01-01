package relayconvert

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeChatHistoryRoundTrip(t *testing.T) {
	var raw dto.OpenAITextResponse
	require.NoError(t, kitutil.UnmarshalJsonStr(`{
   "model":"alias","usage":{"prompt_tokens":20,"completion_tokens":5,"prompt_tokens_details":{"cached_tokens":8}},
   "choices":[{"finish_reason":"tool_calls","message":{
    "role":"assistant","reasoning_content":"part 1\npart 2","content":"说明",
    "tool_calls":[{"id":"a","type":"function","function":{"name":"Read","arguments":"{}"}}]}}]}`, &raw))
	for _, model := range []string{"kimi-k3.2-flash", "k3.2-flash", "deepseek-v4-pro", "deepseek-flash", "glm-5.4"} {
		t.Run(model, func(t *testing.T) {
			info := &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: model, OriginModelName: "alias"}
			resp := ResponseOpenAI2Claude(&raw, info)
			require.Len(t, resp.Content, 3)
			assert.Equal(t, "thinking", resp.Content[0].Type)
			require.NotNil(t, resp.Content[0].Thinking)
			assert.Equal(t, "part 1\npart 2", *resp.Content[0].Thinking)
			assert.Empty(t, resp.Content[0].Signature)
			assert.Equal(t, "说明", resp.Content[1].GetText())
			assert.Equal(t, "tool_use", resp.Content[2].Type)
			assert.Equal(t, "tool_use", resp.StopReason)
			require.NotNil(t, resp.Usage)
			assert.Equal(t, 12, resp.Usage.InputTokens)
			req := dto.ClaudeRequest{Model: "alias", Messages: []dto.ClaudeMessage{
				{Role: "user", Content: "开始"},
				{Role: "assistant", Content: resp.Content},
				{Role: "user", Content: []dto.ClaudeMediaMessage{{Type: "tool_result", ToolUseId: "a", Content: "ok"}}},
			}}
			out, err := ClaudeMessagesRequestToOpenAIChat(req, info)
			require.NoError(t, err)
			require.Len(t, out.Messages, 3)
			msg := out.Messages[1]
			assert.Equal(t, "part 1\npart 2", msg.GetReasoningContent())
			assert.Equal(t, "说明", msg.StringContent())
			calls := msg.ParseToolCalls()
			require.Len(t, calls, 1)
			assert.Equal(t, "a", calls[0].ID)
			assert.Equal(t, "a", out.Messages[2].ToolCallId)
			assert.Equal(t, "ok", out.Messages[2].StringContent())
			assert.Nil(t, out.Messages[2].ReasoningContent)
		})
	}
}

func TestClaudeChatHistoryBoundaries(t *testing.T) {
	var req dto.ClaudeRequest
	require.NoError(t, kitutil.UnmarshalJsonStr(`{"model":"kimi-k3.2-flash","messages":[
    {"role":"user","content":[{"type":"thinking","thinking":"invalid-user"},{"type":"text","text":"提问"}]},
    {"role":"assistant","content":[{"type":"thinking","thinking":"a ","signature":"not-history"},{"type":"redacted_thinking","thinking":"hidden"},{"type":"thinking","thinking":"b"},{"type":"text","text":"答复"}]},
    {"role":"user","content":"继续"},
    {"role":"assistant","content":[{"type":"thinking","thinking":""},{"type":"text","text":"完成"}]}
 ]}`, &req))
	for _, tt := range []struct {
		name     string
		info     *convmeta.Values
		disabled bool
		want     string
	}{
		{"direct", nil, false, "a b"},
		{"disabled", nil, true, ""},
		{"mapped away", &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "other"}, false, ""},
		{"strict chat", &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "gpt-4o"}, false, ""},
		{"router", &convmeta.Values{Options: &convmeta.Options{OpenRouterDialect: true}}, false, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r := req
			if tt.disabled {
				r.Thinking = &dto.Thinking{Type: "disabled"}
			}
			got, err := ClaudeMessagesRequestToOpenAIChat(r, tt.info)
			require.NoError(t, err)
			require.Len(t, got.Messages, 4)
			assert.Nil(t, got.Messages[0].ReasoningContent)
			assert.Equal(t, tt.want, got.Messages[1].GetReasoningContent())
			assert.Nil(t, got.Messages[3].ReasoningContent)
			b, err := kitutil.Marshal(got)
			require.NoError(t, err)
			for _, s := range []string{"not-history", "hidden", "invalid-user"} {
				assert.NotContains(t, string(b), s)
			}
			if tt.want == "" {
				assert.NotContains(t, string(b), "reasoning_content")
			}
		})
	}
}

func TestClaudeChatHistoryMixedStream(t *testing.T) {
	for _, first := range []bool{true, false} {
		info := &convmeta.Values{SendResponseCount: 1, ChannelMetaAttached: true, UpstreamModelName: "kimi-k3.2-flash"}
		if !first {
			start := StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{Choices: []dto.ChatCompletionsStreamResponseChoice{{}}}, info)
			require.Len(t, start, 1)
			info.IncrSendResponseCount()
		}
		var chunk dto.ChatCompletionsStreamResponse
		require.NoError(t, kitutil.UnmarshalJsonStr(`{"choices":[{"delta":{"reasoning_content":"part","content":"说明","tool_calls":[{"index":0,"id":"r","function":{"name":"Read","arguments":"{}"}}]},"finish_reason":"tool_calls"}]}`, &chunk))
		events := StreamResponseOpenAI2Claude(&chunk, info)
		info.IncrSendResponseCount()
		events = append(events, StreamResponseOpenAI2Claude(&dto.ChatCompletionsStreamResponse{Usage: &dto.Usage{PromptTokens: 5, CompletionTokens: 1}}, info)...)
		if first {
			require.NotEmpty(t, events)
			require.Equal(t, "message_start", events[0].Type)
			events = events[1:]
		}
		require.Len(t, events, 11)
		for i, typ := range []string{"thinking", "text", "tool_use"} {
			start, delta, stop := events[3*i], events[3*i+1], events[3*i+2]
			require.NotNil(t, start.ContentBlock)
			assert.Equal(t, typ, start.ContentBlock.Type)
			assert.Equal(t, "content_block_delta", delta.Type)
			assert.Equal(t, "content_block_stop", stop.Type)
			for _, e := range []*dto.ClaudeResponse{start, delta, stop} {
				assert.Equal(t, i, e.GetIndex())
			}
		}
		require.NotNil(t, events[1].Delta)
		require.NotNil(t, events[1].Delta.Thinking)
		assert.Equal(t, "part", *events[1].Delta.Thinking)
		assert.Equal(t, "说明", events[4].Delta.GetText())
		assert.Equal(t, "r", events[6].ContentBlock.Id)
		assert.Equal(t, "message_delta", events[9].Type)
		assert.Equal(t, "message_stop", events[10].Type)
		assert.Equal(t, "part", chunk.Choices[0].Delta.GetReasoningContent())
	}
}

func TestClaudeChatHistoryOnlyAndUnknownResponse(t *testing.T) {
	var raw dto.OpenAITextResponse
	require.NoError(t, kitutil.UnmarshalJsonStr(`{"model":"deepseek-v4-pro","choices":[{"message":{"role":"assistant","reasoning_content":"part"}}]}`, &raw))
	resp := ResponseOpenAI2Claude(&raw, nil)
	require.Len(t, resp.Content, 1)
	assert.Equal(t, "thinking", resp.Content[0].Type)
	out, err := ClaudeMessagesRequestToOpenAIChat(dto.ClaudeRequest{
		Model: raw.Model, Messages: []dto.ClaudeMessage{{Role: "assistant", Content: resp.Content}},
	}, nil)
	require.NoError(t, err)
	require.Len(t, out.Messages, 1)
	assert.Equal(t, "part", out.Messages[0].GetReasoningContent())
	assert.Empty(t, out.Messages[0].StringContent())

	unknown := ResponseOpenAI2Claude(&raw, &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "unknown"})
	require.Len(t, unknown.Content, 1)
	assert.Equal(t, "text", unknown.Content[0].Type)
	assert.Nil(t, unknown.Content[0].Thinking)
}
