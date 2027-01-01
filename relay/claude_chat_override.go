package relay

import (
	"fmt"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

func prepareClaudeBody(c *gin.Context, info *relaycommon.RelayInfo, adaptor channel.Adaptor, req *dto.ClaudeRequest, viaResponses bool) ([]byte, bool, *types.NewAPIError) {
	convert := func(request *dto.ClaudeRequest) (any, error) {
		if !viaResponses {
			return adaptor.ConvertClaudeRequest(c, info, request)
		}
		result, err := service.ConvertRequest(c, info, types.RelayFormatOpenAI, request)
		if err != nil {
			return nil, err
		}
		if _, ok := result.Value.(*dto.GeneralOpenAIRequest); !ok {
			return nil, fmt.Errorf("expected OpenAI chat completions request, got %T", result.Value)
		}
		return result.Value, nil
	}
	encode := func(value any) ([]byte, error) {
		data, err := common.Marshal(value)
		if err != nil {
			return nil, err
		}
		return relaycommon.RemoveDisabledFields(data, info.ChannelOtherSettings, info.ChannelSetting.PassThroughBodyEnabled)
	}
	convertError := func(err error) *types.NewAPIError {
		return types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	}

	preview := relaycommon.MayOverrideModel(info.ParamOverride)
	deferred := preview && reasoning.ChatTarget(info, req.Model).InlineToolImages
	if deferred {
		info.ConvOptions().Claude.DeferToolImageInlining = true
	}
	converted, err := convert(req)
	if deferred {
		info.ConvOptions().Claude.DeferToolImageInlining = false
	}
	if err != nil {
		return nil, false, convertError(err)
	}
	if !viaResponses {
		relaycommon.AppendRequestConversionFromRequest(info, converted)
	}
	body, err := encode(converted)
	if err != nil {
		return nil, false, convertError(err)
	}
	chat, isChat := converted.(*dto.GeneralOpenAIRequest)
	if len(info.ParamOverride) == 0 {
		return body, isChat, nil
	}

	// 预览使用独立的上下文，不提交请求头和审计记录。模型变更时从原请求重新转换。
	target := ""
	if isChat && preview {
		projected, err := relaycommon.ApplyParamOverride(body, info.ParamOverride, relaycommon.BuildParamOverrideContext(info))
		if err != nil {
			return nil, false, newAPIErrorFromParamOverride(err)
		}
		target = gjson.GetBytes(projected, "model").Str
		// 通过 URL 指定部署的渠道允许删除 model，此时仍使用原映射的能力。
		changed := target != "" && target != chat.Model
		if changed || deferred {
			original := info.UpstreamModelName
			next := *req
			if changed {
				next.Model = target
				info.UpstreamModelName = target
			}
			adapted, err := convert(&next)
			info.UpstreamModelName = original
			if err != nil {
				return nil, false, convertError(err)
			}
			finalChat, ok := adapted.(*dto.GeneralOpenAIRequest)
			if !ok {
				return nil, false, newAPIErrorFromParamOverride(fmt.Errorf("模型覆盖改变了上游协议，请改用 model_mapping"))
			}
			// 条件、前后缀及复制操作仍以覆盖前的模型名为输入。
			finalChat.Model = chat.Model
			body, err = encode(finalChat)
			if err != nil {
				return nil, false, convertError(err)
			}
		}
	}

	body, err = relaycommon.ApplyParamOverrideWithRelayInfo(body, info)
	if err != nil {
		return nil, false, newAPIErrorFromParamOverride(err)
	}
	if isChat {
		final := gjson.GetBytes(body, "model").Str
		if preview && final != target || !preview && final != "" && final != chat.Model {
			return nil, false, newAPIErrorFromParamOverride(fmt.Errorf("模型覆盖条件与目标模型参数冲突，请改用 model_mapping"))
		}
		if final != "" && final != chat.Model {
			info.UpstreamModelName = final
			info.IsModelMapped = final != info.OriginModelName
		}
		info.ReasoningEffort = gjson.GetBytes(body, "reasoning_effort").Str
	}
	return body, isChat, nil
}
