package relay

import (
	"bytes"
	"fmt"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// 初次估算还不知道上游是否接收历史。只补算最终 Chat 请求实际携带的部分。
func accountClaudeChatHistory(c *gin.Context, info *relaycommon.RelayInfo, req *dto.ClaudeRequest, body []byte) *types.NewAPIError {
	check := setting.ShouldCheckPromptSensitive()
	if (!check && !constant.CountToken) || !bytes.Contains(body, []byte(`"reasoning_content"`)) {
		return nil
	}
	extra := 0
	blocked := false
	gjson.GetBytes(body, "messages").ForEach(func(_, msg gjson.Result) bool {
		if msg.Get("role").Str != "assistant" {
			return true
		}
		text := msg.Get("reasoning_content").Str
		if text == "" {
			return true
		}
		if check {
			if hit, _ := service.CheckSensitiveText(text); hit {
				blocked = true
				return false
			}
		}
		if constant.CountToken {
			extra += service.CountTextToken(text, info.UpstreamModelName)
		}
		return true
	})
	if blocked {
		return types.NewError(fmt.Errorf("助手历史包含敏感内容"), types.ErrorCodeSensitiveWordsDetected, types.ErrOptionWithSkipRetry())
	}
	if extra == 0 {
		return nil
	}

	tokens := info.GetEstimatePromptTokens() + extra
	if info.Billing != nil && !info.PriceData.FreeModel && !info.PriceData.UsePrice {
		target, err := historyReservationTarget(info, req, tokens)
		if err != nil {
			return types.NewErrorWithStatusCode(err, types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		if target > info.Billing.GetPreConsumedQuota() {
			if err := info.Billing.Reserve(target); err != nil {
				return types.NewError(err, types.ErrorCodeUpdateDataError, types.ErrOptionWithSkipRetry())
			}
			info.FinalPreConsumedQuota = info.Billing.GetPreConsumedQuota()
		}
	}
	info.SetEstimatePromptTokens(tokens)
	common.SetContextKey(c, constant.ContextKeyPromptTokens, tokens)
	return nil
}

func historyReservationTarget(info *relaycommon.RelayInfo, req *dto.ClaudeRequest, tokens int) (int, error) {
	if info.TieredBillingSnapshot == nil {
		maxTokens := 0
		if req.MaxTokens != nil {
			maxTokens = int(*req.MaxTokens)
		}
		return helper.RatioPreConsumeQuota(tokens, maxTokens, info.PriceData.ModelRatio, info.PriceData.GroupRatioInfo.GroupRatio)
	}
	snap := *info.TieredBillingSnapshot
	input := billingexpr.RequestInput{}
	if info.BillingRequestInput != nil {
		input = *info.BillingRequestInput
	}
	result, err := billingexpr.ComputeTieredQuotaWithRequest(&snap, billingexpr.TokenParams{P: float64(tokens), Len: float64(tokens), C: float64(snap.EstimatedCompletionTokens)}, input)
	if err != nil {
		return 0, err
	}
	if result.Clamp != nil {
		return 0, result.Clamp
	}
	snap.EstimatedPromptTokens = tokens
	snap.EstimatedQuotaBeforeGroup = result.ActualQuotaBeforeGroup
	snap.EstimatedQuotaAfterGroup = result.ActualQuotaAfterGroup
	snap.EstimatedTier = result.MatchedTier
	info.TieredBillingSnapshot = &snap
	return snap.EstimatedQuotaAfterGroup, nil
}
