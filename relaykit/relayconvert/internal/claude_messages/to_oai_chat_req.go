package claudemessages

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	relaymedia "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/media"
	kitutil "github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/reasoning"
)

const (
	webSearchMaxUsesLow    = 1
	webSearchMaxUsesMedium = 5
	webSearchMaxUsesHigh   = 10
)

type openRouterRequestReasoning struct {
	Enabled   bool   `json:"enabled"`
	Effort    string `json:"effort,omitempty"`
	MaxTokens int    `json:"max_tokens,omitempty"`
	Exclude   bool   `json:"exclude,omitempty"`
}

func ClaudeMessagesRequestToOpenAIChat(claudeRequest dto.ClaudeRequest, info convmeta.Meta) (*dto.GeneralOpenAIRequest, error) {
	return ClaudeMessagesRequestToOpenAIChatWithContext(context.Background(), claudeRequest, info)
}

func ClaudeMessagesRequestToOpenAIChatWithContext(ctx context.Context, claudeRequest dto.ClaudeRequest, info convmeta.Meta) (*dto.GeneralOpenAIRequest, error) {
	openAIRequest := dto.GeneralOpenAIRequest{
		Model:       claudeRequest.Model,
		Temperature: claudeRequest.Temperature,
	}
	if claudeRequest.MaxTokens != nil {
		openAIRequest.MaxTokens = kitutil.GetPointer(*claudeRequest.MaxTokens)
	}
	if claudeRequest.TopP != nil {
		openAIRequest.TopP = kitutil.GetPointer(*claudeRequest.TopP)
	}
	if claudeRequest.TopK != nil {
		openAIRequest.TopK = kitutil.GetPointer(*claudeRequest.TopK)
	}
	if claudeRequest.Stream != nil {
		openAIRequest.Stream = kitutil.GetPointer(*claudeRequest.Stream)
	}

	isOpenRouter := convmeta.OptionsOf(info).OpenRouterDialect
	target := reasoning.ChatTarget(info, claudeRequest.Model)
	inlineToolImages := target.InlineToolImages && !convmeta.OptionsOf(info).Claude.DeferToolImageInlining
	thinkingAllowed := claudeRequest.Thinking == nil || claudeRequest.Thinking.Type != "disabled"
	preserveHistory := target.PreserveHistory && thinkingAllowed
	var effort string
	if len(claudeRequest.OutputConfig) != 0 {
		effort = claudeRequest.GetEfforts()
	}
	if effort != "" {
		if thinkingAllowed && !isOpenRouter {
			openAIRequest.ReasoningEffort = target.MapEffort(effort)
		}
		// 同一请求重试可能切换到不支持档位的目标，日志应以本次转换为准。
		if info != nil {
			info.SetReasoningEffort(openAIRequest.ReasoningEffort)
		}
	}
	if isOpenRouter {
		if effort != "" {
			effortBytes, _ := kitutil.Marshal(effort)
			openAIRequest.Verbosity = effortBytes
		}
		if claudeRequest.Thinking != nil {
			var reasoningConfig openRouterRequestReasoning
			if claudeRequest.Thinking.Type == "enabled" {
				reasoningConfig = openRouterRequestReasoning{
					Enabled:   true,
					MaxTokens: claudeRequest.Thinking.GetBudgetTokens(),
				}
			} else if claudeRequest.Thinking.Type == "adaptive" {
				reasoningConfig = openRouterRequestReasoning{
					Enabled: true,
				}
			}
			reasoningJSON, err := kitutil.Marshal(reasoningConfig)
			if err != nil {
				return nil, fmt.Errorf("failed to marshal reasoning: %w", err)
			}
			openAIRequest.Reasoning = reasoningJSON
		}
	} else if info != nil {
		thinkingSuffix := "-thinking"
		if strings.HasSuffix(info.GetOriginModelName(), thinkingSuffix) &&
			!strings.HasSuffix(openAIRequest.Model, thinkingSuffix) {
			openAIRequest.Model = openAIRequest.Model + thinkingSuffix
		}
	}

	if len(claudeRequest.StopSequences) == 1 {
		openAIRequest.Stop = claudeRequest.StopSequences[0]
	} else if len(claudeRequest.StopSequences) > 1 {
		openAIRequest.Stop = claudeRequest.StopSequences
	}

	tools, _ := kitutil.Any2Type[[]dto.Tool](claudeRequest.Tools)
	openAITools := make([]dto.ToolCallRequest, 0)
	for _, claudeTool := range tools {
		openAITool := dto.ToolCallRequest{
			Type: "function",
			Function: dto.FunctionRequest{
				Name:        claudeTool.Name,
				Description: claudeTool.Description,
				Parameters:  claudeTool.InputSchema,
			},
		}
		openAITools = append(openAITools, openAITool)
	}
	openAIRequest.Tools = openAITools

	openAIMessages := make([]dto.Message, 0)
	if claudeRequest.System != nil {
		if claudeRequest.IsStringSystem() && claudeRequest.GetStringSystem() != "" {
			openAIMessage := dto.Message{
				Role: "system",
			}
			openAIMessage.SetStringContent(claudeRequest.GetStringSystem())
			openAIMessages = append(openAIMessages, openAIMessage)
		} else {
			systems := claudeRequest.ParseSystem()
			if len(systems) > 0 {
				openAIMessage := dto.Message{
					Role: "system",
				}
				isOpenRouterClaude := isOpenRouter && strings.HasPrefix(convmeta.UpstreamModelName(info), "anthropic/claude")
				if isOpenRouterClaude {
					systemMediaMessages := make([]dto.MediaContent, 0, len(systems))
					for _, system := range systems {
						message := dto.MediaContent{
							Type:         "text",
							Text:         system.GetText(),
							CacheControl: system.CacheControl,
						}
						systemMediaMessages = append(systemMediaMessages, message)
					}
					openAIMessage.SetMediaContent(systemMediaMessages)
				} else {
					systemStr := ""
					for _, system := range systems {
						if system.Text != nil {
							systemStr += *system.Text
						}
					}
					openAIMessage.SetStringContent(systemStr)
				}
				openAIMessages = append(openAIMessages, openAIMessage)
			}
		}
	}

	// 并行调用的 tool 消息必须连续，图片等本轮工具结果齐全后再交给 user 消息。
	var toolImages []dto.MediaContent
	flushToolImages := func() {
		if len(toolImages) != 0 {
			msg := dto.Message{Role: "user"}
			msg.SetMediaContent(toolImages)
			openAIMessages = append(openAIMessages, msg)
			toolImages = nil
		}
	}
	for _, claudeMessage := range claudeRequest.Messages {
		if claudeMessage.Role != "user" || claudeMessage.IsStringContent() {
			flushToolImages()
		}
		openAIMessage := dto.Message{
			Role: claudeMessage.Role,
		}
		if claudeMessage.IsStringContent() {
			openAIMessage.SetStringContent(claudeMessage.GetStringContent())
		} else {
			content, err := claudeMessage.ParseContent()
			if err != nil {
				return nil, err
			}
			var toolCalls []dto.ToolCallRequest
			var history strings.Builder
			mediaMessages := make([]dto.MediaContent, 0, len(content))

			for _, mediaMsg := range content {
				switch mediaMsg.Type {
				case "thinking":
					if preserveHistory && claudeMessage.Role == "assistant" && mediaMsg.Thinking != nil {
						history.WriteString(*mediaMsg.Thinking)
					}
				case "text", "input_text":
					message := dto.MediaContent{
						Type:         "text",
						Text:         mediaMsg.GetText(),
						CacheControl: mediaMsg.CacheControl,
					}
					mediaMessages = append(mediaMessages, message)
				case "image":
					imageData := fmt.Sprintf("data:%s;base64,%s", mediaMsg.Source.MediaType, mediaMsg.Source.Data)
					mediaMessage := dto.MediaContent{
						Type:     "image_url",
						ImageUrl: &dto.MessageImageUrl{Url: imageData},
					}
					mediaMessages = append(mediaMessages, mediaMessage)
				case "tool_use":
					toolCall := dto.ToolCallRequest{
						ID:   mediaMsg.Id,
						Type: "function",
						Function: dto.FunctionRequest{
							Name:      mediaMsg.Name,
							Arguments: requestToJSONString(mediaMsg.Input),
						},
					}
					toolCalls = append(toolCalls, toolCall)
				case "tool_result":
					toolName := mediaMsg.Name
					if toolName == "" {
						toolName = claudeRequest.SearchToolNameByToolCallId(mediaMsg.ToolUseId)
					}
					oaiToolMessage := dto.Message{
						Role:       "tool",
						Name:       &toolName,
						ToolCallId: mediaMsg.ToolUseId,
					}
					if mediaMsg.IsStringContent() {
						oaiToolMessage.SetStringContent(mediaMsg.GetStringContent())
					} else {
						text, images, err := chatToolResult(ctx, mediaMsg, inlineToolImages)
						if err != nil {
							return nil, err
						}
						oaiToolMessage.SetStringContent(text)
						toolImages = append(toolImages, images...)
					}
					openAIMessages = append(openAIMessages, oaiToolMessage)
				}
			}

			if history.Len() > 0 {
				openAIMessage.ReasoningContent = kitutil.GetPointer(history.String())
				if len(toolCalls) == 0 && len(mediaMessages) == 0 {
					openAIMessage.SetStringContent("")
				}
			}
			if len(toolCalls) > 0 {
				openAIMessage.SetToolCalls(toolCalls)
				// 同一轮可以同时包含说明文字和工具调用，两者都属于助手历史。
				if history.Len() > 0 {
					var text strings.Builder
					for _, part := range mediaMessages {
						text.WriteString(part.Text)
					}
					if text.Len() > 0 {
						openAIMessage.SetStringContent(text.String())
					}
				}
			}
			if len(mediaMessages) > 0 && len(toolCalls) == 0 {
				if len(toolImages) > 0 {
					mediaMessages = append(toolImages, mediaMessages...)
					toolImages = nil
				}
				openAIMessage.SetMediaContent(mediaMessages)
			}
		}
		if len(openAIMessage.ParseContent()) > 0 || len(openAIMessage.ToolCalls) > 0 {
			openAIMessages = append(openAIMessages, openAIMessage)
		}
	}

	flushToolImages()
	openAIRequest.Messages = openAIMessages
	return &openAIRequest, nil
}

func chatToolResult(ctx context.Context, result dto.ClaudeMediaMessage, inline bool) (string, []dto.MediaContent, error) {
	parts := dto.ClaudeToolResultBlocks(result.Content)
	if parts == nil {
		encoded, err := kitutil.Marshal(result.Content)
		return string(encoded), nil, err
	}
	var images []dto.MediaContent
	imageIndex := 0
	// ParseContent 生成的临时数组可就地替换，扩展字段和普通 JSON 值不经过内容块结构体。
	for i, value := range parts {
		block, _ := value.(map[string]any)
		if block["type"] != "image" {
			// 保持标准文本块原有的序列化顺序。
			if text, ok := block["text"].(string); ok && len(block) == 2 && block["type"] == "text" {
				parts[i] = dto.ClaudeMediaMessage{Type: "text", Text: &text}
			}
			continue
		}
		part, err := kitutil.Any2Type[dto.ClaudeMediaMessage](block)
		if err != nil {
			return "", nil, fmt.Errorf("tool_result %q 图片格式无效: %w", result.ToolUseId, err)
		}
		source := part.ToFileSource()
		if source == nil {
			return "", nil, fmt.Errorf("tool_result %q 的图片缺少来源", result.ToolUseId)
		}
		url := source.GetRawData()
		if !source.IsURL() || inline {
			data, mime := url, part.Source.MediaType
			if source.IsURL() {
				data, mime, err = relaymedia.ResolveBase64Data(ctx, source, "Claude 工具图片")
				if err != nil || data == "" {
					return "", nil, fmt.Errorf("tool_result %q 无法读取工具图片，请检查图片地址或提供 Base64 图片", result.ToolUseId)
				}
			}
			if !strings.HasPrefix(mime, "image/") {
				return "", nil, fmt.Errorf("tool_result %q 的图片类型无效", result.ToolUseId)
			}
			url = "data:" + mime + ";base64," + data
		}
		imageIndex++
		label := fmt.Sprintf("[tool_result %q image %d]", result.ToolUseId, imageIndex)
		parts[i] = dto.ClaudeMediaMessage{Type: "text", Text: &label}
		images = append(images,
			dto.MediaContent{Type: "text", Text: label},
			dto.MediaContent{Type: "image_url", ImageUrl: &dto.MessageImageUrl{Url: url}},
		)
	}
	encoded, err := kitutil.Marshal(parts)
	return string(encoded), images, err
}

func requestToJSONString(v interface{}) string {
	b, err := kitutil.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}
