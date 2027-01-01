package reasoning

import (
	"strings"

	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
)

// ChatCapabilities 描述目标 Chat 接口的扩展字段，未知目标沿用标准协议。
type ChatCapabilities struct {
	PreserveHistory  bool
	InlineToolImages bool
	effort           map[string]string
}

// 只映射客户端显式给出的档位，未识别的值交给上游使用默认设置。
func (c ChatCapabilities) MapEffort(value string) string {
	return c.effort[strings.ToLower(strings.TrimSpace(value))]
}

var (
	fiveLevels   = map[string]string{"low": "low", "medium": "medium", "high": "high", "xhigh": "xhigh", "max": "max"}
	threeWithMax = map[string]string{"low": "low", "medium": "high", "high": "high", "xhigh": "max", "max": "max"}
	// DeepSeek 的 xhigh 对应 high，仅 max 请求最高档。
	deepSeekLevels = map[string]string{"low": "low", "medium": "high", "high": "high", "xhigh": "high", "max": "max"}
	upToHigh       = map[string]string{"low": "low", "medium": "medium", "high": "high", "xhigh": "high", "max": "high"}
	upToXHigh      = map[string]string{"low": "low", "medium": "medium", "high": "high", "xhigh": "xhigh", "max": "xhigh"}
)

// ChatTarget 使用映射后的模型名，不根据入口别名或渠道编号猜测能力。
func ChatTarget(info convmeta.Meta, model string) ChatCapabilities {
	if convmeta.OptionsOf(info).OpenRouterDialect {
		return ChatCapabilities{}
	}
	if upstream := convmeta.UpstreamModelName(info); upstream != "" {
		model = upstream
	}
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "kimi-k3.2-flash":
		return ChatCapabilities{PreserveHistory: true, InlineToolImages: true, effort: fiveLevels}
	case "kimi-k3.1-pro", "kimi-k3.1-pro-highspeed", "kimi-k3",
		"k3.2-flash", "k3.1-pro", "k3.1-pro-highspeed", "k3", "k3-256k":
		return ChatCapabilities{PreserveHistory: true, InlineToolImages: true, effort: threeWithMax}
	case "glm-5.4":
		return ChatCapabilities{PreserveHistory: true, effort: threeWithMax}
	case "deepseek-v4-pro", "deepseek-v4-flash", "deepseek-flash":
		return ChatCapabilities{PreserveHistory: true, effort: deepSeekLevels}
	case "o1", "o3", "o3-mini", "o4-mini", "gpt-5", "gpt-5-mini", "gpt-5-nano", "gpt-5.1":
		return ChatCapabilities{effort: upToHigh}
	case "gpt-5.2", "gpt-5.4", "gpt-5.4-mini", "gpt-5.4-nano":
		return ChatCapabilities{effort: upToXHigh}
	}
	return ChatCapabilities{}
}
