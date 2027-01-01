package relayconvert

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeChatEffortByTarget(t *testing.T) {
	levels := []string{"low", "medium", "high", "xhigh", "max"}
	for _, tc := range []struct {
		model string
		want  []string
	}{
		{"kimi-k3.2-flash", levels},
		{"k3.2-flash", []string{"low", "high", "high", "max", "max"}},
		{"kimi-k3.1-pro", []string{"low", "high", "high", "max", "max"}},
		{"deepseek-v4-pro", []string{"low", "high", "high", "high", "max"}},
		{"deepseek-flash", []string{"low", "high", "high", "high", "max"}},
		{"glm-5.4", []string{"low", "high", "high", "max", "max"}},
		{"gpt-5", []string{"low", "medium", "high", "high", "high"}},
		{"gpt-5.4", []string{"low", "medium", "high", "xhigh", "xhigh"}},
		{"o3", []string{"low", "medium", "high", "high", "high"}},
	} {
		for i, level := range levels {
			t.Run(tc.model+"/"+level, func(t *testing.T) {
				var req dto.ClaudeRequest
				require.NoError(t, kitutil.UnmarshalJsonStr(`{"model":"alias","thinking":{"type":"adaptive"},"output_config":{"effort":"`+level+`"},"temperature":0.7,"top_p":0.8,"top_k":7,"max_tokens":32000,"messages":[{"role":"user","content":"hello"}]}`, &req))
				info := &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: tc.model, OriginModelName: "alias"}
				res, err := ConvertRequest(nil, info, types.RelayFormatOpenAI, &req)
				require.NoError(t, err)
				out := res.Value.(*dto.GeneralOpenAIRequest)
				assert.Equal(t, tc.want[i], out.ReasoningEffort)
				assert.Equal(t, tc.want[i], info.GetReasoningEffort())
				assert.Equal(t, level, req.GetEfforts())
				assert.Equal(t, req.Temperature, out.Temperature)
				assert.Equal(t, req.TopP, out.TopP)
				assert.Equal(t, req.TopK, out.TopK)
				assert.Equal(t, req.MaxTokens, out.MaxTokens)
				assert.Empty(t, out.THINKING)
				assert.Empty(t, out.Reasoning)
				assert.Empty(t, out.Verbosity)
			})
		}
	}
}

func TestClaudeChatEffortBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, model, config string
		thinking            *dto.Thinking
		router              bool
	}{
		{"no effort", "kimi-k3.2-flash", `{}`, &dto.Thinking{Type: "adaptive"}, false},
		{"disabled", "kimi-k3.2-flash", `{"effort":"high"}`, &dto.Thinking{Type: "disabled"}, false},
		{"unknown value", "kimi-k3.2-flash", `{"effort":"surprise"}`, nil, false},
		{"invalid type", "kimi-k3.2-flash", `{"effort":2}`, nil, false},
		{"plain model", "gpt-4o", `{"effort":"high"}`, nil, false},
		{"similar name", "kimi-k3.2-flash-custom", `{"effort":"high"}`, nil, false},
		{"explicit suffix", "gpt-5-low", `{"effort":"high"}`, nil, false},
		{"router", "kimi-k3.2-flash", `{"effort":"high"}`, &dto.Thinking{Type: "adaptive"}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := dto.ClaudeRequest{Model: "kimi-k3.2-flash", OutputConfig: []byte(tc.config), Thinking: tc.thinking}
			info := &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: tc.model, Options: &convmeta.Options{OpenRouterDialect: tc.router}}
			out, err := ClaudeMessagesRequestToOpenAIChat(req, info)
			require.NoError(t, err)
			data, err := kitutil.Marshal(out)
			require.NoError(t, err)
			assert.NotContains(t, string(data), "reasoning_effort")
			assert.Empty(t, info.GetReasoningEffort())
			if tc.router {
				assert.JSONEq(t, `{"enabled":true}`, string(out.Reasoning))
				assert.JSONEq(t, `"high"`, string(out.Verbosity))
			}
		})
	}
}

func TestClaudeChatEffortWithoutRelayInfo(t *testing.T) {
	req := dto.ClaudeRequest{Model: "kimi-k3.2-flash", OutputConfig: []byte(`{"effort":"xhigh"}`)}
	out, err := ClaudeMessagesRequestToOpenAIChat(req, nil)
	require.NoError(t, err)
	assert.Equal(t, "xhigh", out.ReasoningEffort)
	data, err := kitutil.Marshal(out)
	require.NoError(t, err)
	assert.Contains(t, string(data), `"reasoning_effort":"xhigh"`)
	assert.NotContains(t, string(data), "temperature")
	assert.NotContains(t, string(data), "top_p")
}

func TestClaudeChatEffortRecomputedOnRetry(t *testing.T) {
	req := dto.ClaudeRequest{Model: "alias", OutputConfig: []byte(`{"effort":"xhigh"}`)}
	info := &convmeta.Values{ChannelMetaAttached: true}
	for _, attempt := range []struct{ model, want string }{
		{"k3.2-flash", "max"},
		{"deepseek-v4-pro", "high"},
		{"unknown", ""},
	} {
		info.UpstreamModelName = attempt.model
		out, err := ClaudeMessagesRequestToOpenAIChat(req, info)
		require.NoError(t, err)
		assert.Equal(t, attempt.want, out.ReasoningEffort)
		assert.Equal(t, attempt.want, info.GetReasoningEffort())
	}
}
