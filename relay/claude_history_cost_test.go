package relay

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relay/channel/openai"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type historyReservation struct {
	relaycommon.BillingSettler
	amount int
	fail   bool
}

func (r *historyReservation) GetPreConsumedQuota() int { return r.amount }
func (r *historyReservation) Reserve(q int) error {
	if r.fail {
		return errors.New("拒绝追加预扣")
	}
	r.amount = max(r.amount, q)
	return nil
}

func TestClaudeHistoryUpstreamAttempt(t *testing.T) {
	old := constant.CountToken
	constant.CountToken = true
	t.Cleanup(func() { constant.CountToken = old })
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"模拟上游失败","type":"invalid_request_error"}}`))
	}))
	defer server.Close()
	history := strings.Repeat("abc ", 1200)
	origin := "kimi-k3.2-flash"
	base := common.PreConsumedQuota + 120
	extra := service.CountTextToken(history, origin)
	require.Positive(t, extra)
	for _, tc := range []struct {
		name, model                    string
		tiered, fail, sensitive, fixed bool
	}{
		{name: "ratio", model: origin}, {name: "tiered", model: origin, tiered: true},
		{name: "reservation failed", model: origin, fail: true}, {name: "tiered reservation failed", model: origin, fail: true, tiered: true},
		{name: "sensitive", model: origin, sensitive: true},
		{name: "unsupported", model: "gpt-4o"}, {name: "fixed", model: origin, fixed: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
			common.SetContextKey(c, constant.ContextKeyChannelType, constant.ChannelTypeOpenAI)
			common.SetContextKey(c, constant.ContextKeyOriginalModel, origin)
			common.SetContextKey(c, constant.ContextKeyChannelBaseUrl, server.URL)
			if tc.model != origin {
				c.Set("model_mapping", `{"kimi-k3.2-flash":"gpt-4o"}`)
			}
			thought := history
			if tc.sensitive {
				require.True(t, setting.ShouldCheckPromptSensitive())
				require.NotEmpty(t, setting.SensitiveWords)
				thought = setting.SensitiveWords[0]
			}
			req := &dto.ClaudeRequest{Model: origin, MaxTokens: common.GetPointer[uint](100), Messages: []dto.ClaudeMessage{
				{Role: "user", Content: "start"},
				{Role: "assistant", Content: []dto.ClaudeMediaMessage{{Type: "thinking", Thinking: &thought}, {Type: "text", Text: common.GetPointer("ok")}}},
				{Role: "user", Content: "next"},
			}}
			billing := &historyReservation{amount: base + 100, fail: tc.fail}
			info := &relaycommon.RelayInfo{OriginModelName: origin, RelayFormat: types.RelayFormatClaude, Request: req, Billing: billing}
			info.PriceData.ModelRatio = 1
			info.PriceData.GroupRatioInfo.GroupRatio = 1
			info.PriceData.UsePrice = tc.fixed
			info.SetEstimatePromptTokens(base)
			if tc.tiered {
				expr := `len > ` + fmt.Sprint(base) + ` ? tier("big", p * 2 + c) : tier("small", p + c)`
				info.TieredBillingSnapshot = &billingexpr.BillingSnapshot{ExprString: expr, ExprHash: billingexpr.ExprHashString(expr), GroupRatio: 1, EstimatedPromptTokens: base, EstimatedCompletionTokens: 100, QuotaPerUnit: 1_000_000, EstimatedTier: "small", BillingMode: "tiered_expr"}
			}
			before := calls.Load()
			err := ClaudeHelper(c, info)
			require.NotNil(t, err)
			if tc.fail || tc.sensitive {
				assert.Equal(t, before, calls.Load())
			} else {
				require.Equal(t, before+1, calls.Load())
			}
			want := base + 100
			if tc.model == origin && !tc.fail && !tc.sensitive && !tc.fixed {
				want += extra
				if tc.tiered {
					want += base + extra
				}
			}
			assert.Equal(t, want, billing.amount)
			assert.Equal(t, base, info.GetEstimatePromptTokens(), "失败重试前须恢复基础估算")
			if tc.tiered {
				assert.Equal(t, "small", info.TieredBillingSnapshot.EstimatedTier)
			}
		})
	}
}

func TestClaudeHistoryFallbackAndReportedUsage(t *testing.T) {
	old := constant.CountToken
	constant.CountToken = true
	t.Cleanup(func() { constant.CountToken = old })
	const model = "kimi-k3.2-flash"
	history := strings.Repeat("a", 11090)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/messages", nil)
	info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatClaude, ChannelMeta: &relaycommon.ChannelMeta{
		UpstreamModelName: model, ChannelType: constant.ChannelTypeOpenAI,
	}}
	info.SetEstimatePromptTokens(16)
	data := []byte(`{"messages":[{"role":"assistant","reasoning_content":"` + history + `"},{"role":"user","content":"ok"}]}`)
	require.Nil(t, accountClaudeChatHistory(c, info, &dto.ClaudeRequest{}, data))
	estimate := 16 + service.CountTextToken(history, model)
	require.Greater(t, estimate, 16)
	assert.Equal(t, estimate, info.GetEstimatePromptTokens())
	assert.Equal(t, estimate, service.ResponseText2Usage(c, "ok", model, info.GetEstimatePromptTokens()).PromptTokens)
	for _, tc := range []struct {
		usage string
		want  int
	}{
		{`{}`, estimate},
		{`{"prompt_tokens":111860,"prompt_tokens_details":{"cached_tokens":105709},"completion_tokens":1358}`, 111860},
	} {
		body := `{"model":"kimi-k3.2-flash","choices":[{"message":{"role":"assistant","content":"ok"}}],"usage":` + tc.usage + `}`
		u, err := openai.OpenaiHandler(c, info, &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))})
		require.Nil(t, err)
		require.NotNil(t, u)
		assert.Equal(t, tc.want, u.PromptTokens)
		if tc.want == 111860 {
			assert.Equal(t, 105709, u.PromptTokensDetails.CachedTokens)
		}
	}
}
