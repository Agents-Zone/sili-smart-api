package claudemessages

import (
	"context"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	relaymedia "github.com/QuantumNous/new-api/relaykit/relayconvert/internal/media"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChatToolResultImages(t *testing.T) {
	relaymedia.SetMediaResolver(relaymedia.MediaResolver{GetBase64Data: func(_ context.Context, src types.FileSource, _ ...string) (string, string, error) {
		require.Equal(t, "https://example.org/2.png", src.GetRawData())
		return "Z2hp", "image/png", nil
	}})
	t.Cleanup(func() { relaymedia.SetMediaResolver(relaymedia.MediaResolver{}) })
	var req dto.ClaudeRequest
	require.NoError(t, kitutil.UnmarshalJsonStr(`{"messages":[
      {"role":"assistant","content":[
        {"type":"tool_use","id":"call_a","name":"Read","input":{}},
        {"type":"tool_use","id":"call_b","name":"Read","input":{}},
        {"type":"tool_use","id":"call_c","name":"List","input":{}}]},
      {"role":"user","content":[
        {"type":"tool_result","tool_use_id":"call_a","content":[
          {"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}}]}]},
      {"role":"user","content":[
        {"type":"tool_result","tool_use_id":"call_b","content":[
          {"type":"text","text":"工具原文"},
          {"type":"image","source":{"type":"url","url":"https://example.org/2.png"}},
          {"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"ZGVm"}}]},
        {"type":"tool_result","tool_use_id":"call_c","content":"ok"},
        {"type":"text","text":"比较这些图片"}]},
      {"role":"assistant","content":"done"}]}`, &req))

	for _, model := range []string{"kimi-k3.2-flash", "other-model"} {
		t.Run(model, func(t *testing.T) {
			req.Model = model
			got, err := ClaudeMessagesRequestToOpenAIChat(req, nil)
			require.NoError(t, err)
			require.Len(t, got.Messages, 6)
			msgs := got.Messages
			assert.Equal(t, "assistant", msgs[0].Role)
			for i, id := range []string{"call_a", "call_b", "call_c"} {
				tool := msgs[i+1]
				assert.Equal(t, "tool", tool.Role)
				assert.Equal(t, id, tool.ToolCallId)
				require.True(t, tool.IsStringContent())
				assert.NotEmpty(t, tool.StringContent())
				assert.NotContains(t, tool.StringContent(), "YWJj")
				assert.NotContains(t, tool.StringContent(), "ZGVm")
				assert.NotContains(t, tool.StringContent(), "https://")
			}
			assert.Contains(t, msgs[2].StringContent(), "工具原文")
			assert.Equal(t, "ok", msgs[3].StringContent())
			assert.Equal(t, "user", msgs[4].Role)
			parts := msgs[4].ParseContent()
			require.Len(t, parts, 7)
			remote := "https://example.org/2.png"
			if model == "kimi-k3.2-flash" {
				remote = "data:image/png;base64,Z2hp"
			}
			for i, url := range []string{"data:image/png;base64,YWJj", remote, "data:image/jpeg;base64,ZGVm"} {
				label := parts[2*i]
				assert.Equal(t, "text", label.Type)
				assert.Contains(t, label.Text, []string{"call_a", "call_b", "call_b"}[i])
				img := parts[2*i+1]
				assert.Equal(t, "image_url", img.Type)
				require.NotNil(t, img.GetImageMedia())
				assert.Equal(t, url, img.GetImageMedia().Url)
			}
			assert.NotEqual(t, parts[2].Text, parts[4].Text)
			assert.Equal(t, "比较这些图片", parts[6].Text)
			assert.Equal(t, "done", msgs[5].StringContent())
		})
	}
}

func TestChatToolResultImageOnlyAtEnd(t *testing.T) {
	var req dto.ClaudeRequest
	require.NoError(t, kitutil.UnmarshalJsonStr(`{"messages":[{"role":"user","content":[
        {"type":"tool_result","tool_use_id":"r","name":"Read","content":[
            {"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}}]}]}]}`, &req))
	got, err := ClaudeMessagesRequestToOpenAIChat(req, nil)
	require.NoError(t, err)
	require.Len(t, got.Messages, 2)
	assert.Equal(t, "user", got.Messages[1].Role)
	parts := got.Messages[1].ParseContent()
	require.Len(t, parts, 2)
	require.NotNil(t, parts[1].GetImageMedia())
	assert.Equal(t, "data:image/png;base64,YWJj", parts[1].GetImageMedia().Url)
}

func TestChatToolResultMissingImageSource(t *testing.T) {
	var req dto.ClaudeRequest
	require.NoError(t, kitutil.UnmarshalJsonStr(`{"messages":[{"role":"user","content":[
        {"type":"tool_result","tool_use_id":"bad","content":[{"type":"image"}]}]}]}`, &req))
	_, err := ClaudeMessagesRequestToOpenAIChat(req, nil)
	require.Error(t, err)
	assert.ErrorContains(t, err, "bad")
}
