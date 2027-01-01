package relay

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/model_setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestClaudeChatOverride(t *testing.T) {
	const kimi, standard, deep = "kimi-k3.2-flash", "gpt-4o", "deepseek-v4-pro"
	oldCount := constant.CountToken
	constant.CountToken = true
	t.Cleanup(func() { constant.CountToken = oldCount })
	history := strings.Repeat("abc ", 200)
	for _, tt := range []struct {
		name, origin, target, override, effort string
		history, responses                     bool
	}{
		{"drop", kimi, standard, `{"model":"gpt-4o"}`, "", false, false},
		{"restore", standard, kimi, `{"model":"kimi-k3.2-flash"}`, "xhigh", true, false},
		{"remap", kimi, deep, `{"model":"deepseek-v4-pro"}`, "high", true, false},
		{"explicit", kimi, deep, `{"model":"deepseek-v4-pro","reasoning_effort":"low"}`, "low", true, false},
		{"delete", kimi, kimi, `{"operations":[{"mode":"delete","path":"reasoning_effort"}]}`, "", true, false},
		{"conditional", standard, kimi, `{"operations":[{"mode":"set","path":"model","value":"kimi-k3.2-flash","conditions":[{"path":"model","mode":"full","value":"gpt-4o"}]},{"mode":"append","path":"messages.0.content","value":"!"}]}`, "xhigh", true, false},
		{"same", kimi, kimi, `{"temperature":0.25}`, "xhigh", true, false},
		{"retain_url", kimi, standard, `{"model":"gpt-4o"}`, "", false, false},
		{"deployment", kimi, kimi, `{"operations":[{"mode":"delete","path":"model"}]}`, "xhigh", true, false},
		{"mapped", "alias", deep, `{"operations":[{"mode":"set","path":"model","value":"deepseek-v4-pro","conditions":[{"path":"upstream_model","mode":"full","value":"kimi-k3.2-flash"}]}]}`, "high", true, false},
		{"unstable", kimi, standard, `{"operations":[{"mode":"set","path":"model","value":"gpt-4o","conditions":[{"path":"reasoning_effort","mode":"full","value":"xhigh"}]}]}`, "", false, false},
		{"native", kimi, standard, `{"model":"gpt-4o"}`, "", false, false},
		{"gpt5", kimi, "gpt-5", `{"model":"gpt-5"}`, "high", false, false},
		{"responses", kimi, standard, `{"model":"gpt-4o"}`, "", false, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.responses {
				cfg := model_setting.GetGlobalSettings()
				old := cfg.ChatCompletionsToResponsesPolicy
				cfg.ChatCompletionsToResponsesPolicy = model_setting.ChatCompletionsToResponsesPolicy{Enabled: true, AllChannels: true, ModelPatterns: []string{".*"}}
				t.Cleanup(func() { cfg.ChatCompletionsToResponsesPolicy = old })
			}
			sent := make(chan []byte, 1)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost {
					t.Errorf("不应下载工具图片")
					w.WriteHeader(http.StatusNotFound)
					return
				}
				body, _ := io.ReadAll(r.Body)
				sent <- body
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"message":"模拟上游失败","type":"invalid_request_error"}}`))
			}))
			defer server.Close()
			var override map[string]any
			require.NoError(t, common.UnmarshalJsonStr(tt.override, &override))
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
			common.SetContextKey(c, constant.ContextKeyOriginalModel, tt.origin)
			common.SetContextKey(c, constant.ContextKeyChannelParamOverride, override)
			if tt.name == "mapped" {
				c.Set("model_mapping", `{"alias":"kimi-k3.2-flash"}`)
			}
			if tt.name == "native" {
				common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeMoonshot)
			}
			req := &dto.ClaudeRequest{Model: tt.origin, MaxTokens: common.GetPointer[uint](100), OutputConfig: []byte(`{"effort":"xhigh"}`), Messages: []dto.ClaudeMessage{
				{Role: "user", Content: "start"},
				{Role: "assistant", Content: []dto.ClaudeMediaMessage{{Type: "thinking", Thinking: &history}, {Type: "text", Text: common.GetPointer("ok")}}},
				{Role: "user", Content: "next"},
			}}
			if tt.name == "retain_url" {
				img := dto.ClaudeMediaMessage{Type: "image", Source: &dto.ClaudeMessageSource{Type: "url", Url: server.URL + "/image.png"}}
				req.Messages[2].Content = []dto.ClaudeMediaMessage{{Type: "tool_result", ToolUseId: "id", Name: "Read", Content: []dto.ClaudeMediaMessage{img}}}
			}
			base := common.PreConsumedQuota + 120
			billing := &historyReservation{amount: base + 100}
			info := &relaycommon.RelayInfo{OriginModelName: tt.origin, RelayFormat: types.RelayFormatClaude, Request: req, Billing: billing}
			info.PriceData.ModelRatio = 1
			info.PriceData.GroupRatioInfo.GroupRatio = 1
			info.SetEstimatePromptTokens(base)
			apiErr := ClaudeHelper(c, info)
			require.NotNil(t, apiErr)
			if tt.name == "unstable" {
				assert.Equal(t, types.ErrorCodeChannelParamOverrideInvalid, apiErr.GetErrorCode())
				assert.Empty(t, sent)
				assert.Equal(t, base+100, billing.amount)
				return
			}
			require.Len(t, sent, 1, apiErr.Error())
			body := <-sent
			if tt.name == "deployment" {
				assert.False(t, gjson.GetBytes(body, "model").Exists())
			} else {
				assert.Equal(t, tt.target, gjson.GetBytes(body, "model").Str)
			}
			if tt.name == "native" {
				assert.Equal(t, history, gjson.GetBytes(body, "messages.1.content.0.thinking").Str)
				assert.False(t, gjson.GetBytes(body, "messages.1.reasoning_content").Exists())
				assert.Equal(t, base+100, billing.amount)
				return
			}
			if tt.name == "retain_url" {
				assert.Equal(t, server.URL+"/image.png", gjson.GetBytes(body, "messages.3.content.1.image_url.url").Str)
			}
			assert.Equal(t, tt.target, info.UpstreamModelName)
			assert.Equal(t, tt.origin, info.OriginModelName)
			assert.Equal(t, tt.origin, req.Model)
			assert.Equal(t, tt.effort, info.ReasoningEffort)
			if tt.responses {
				assert.Equal(t, tt.effort, gjson.GetBytes(body, "reasoning.effort").Str)
			} else {
				assert.Equal(t, tt.effort, gjson.GetBytes(body, "reasoning_effort").Str)
				assert.Equal(t, tt.history, gjson.GetBytes(body, "messages.1.reasoning_content").Exists())
				if tt.name == "conditional" {
					assert.Equal(t, "start!", gjson.GetBytes(body, "messages.0.content").Str)
				}
				if tt.name == "gpt5" {
					assert.EqualValues(t, 100, gjson.GetBytes(body, "max_completion_tokens").Int())
					assert.False(t, gjson.GetBytes(body, "max_tokens").Exists())
				}
			}
			want := base + 100
			if tt.history {
				want += service.CountTextToken(history, tt.target)
			}
			assert.Equal(t, want, billing.amount)
			assert.Equal(t, base, info.GetEstimatePromptTokens())
		})
	}
}
