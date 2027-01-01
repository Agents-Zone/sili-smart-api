package reasoning

import (
	"strings"

	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
)

// ChatCapabilities 描述目标 Chat 接口的扩展字段，未知目标沿用标准协议。
type ChatCapabilities struct {
	PreserveHistory bool
}

// ChatTarget 使用映射后的模型名，不根据入口别名或渠道编号猜测能力。
func ChatTarget(info convmeta.Meta, model string) ChatCapabilities {
	if convmeta.OptionsOf(info).OpenRouterDialect {
		return ChatCapabilities{}
	}
	if upstream := convmeta.UpstreamModelName(info); upstream != "" {
		model = upstream
	}
	switch strings.ToLower(strings.TrimSpace(model)) {
	case "kimi-k3.2-flash", "kimi-k3.1-pro", "kimi-k3.1-pro-highspeed", "kimi-k3",
		"k3.2-flash", "k3.1-pro", "k3.1-pro-highspeed", "k3", "k3-256k",
		"deepseek-v4-pro", "deepseek-v4-flash", "deepseek-flash", "glm-5.4":
		return ChatCapabilities{PreserveHistory: true}
	}
	return ChatCapabilities{}
}
