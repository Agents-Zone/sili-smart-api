package dto

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeToolResultImageMetadata(t *testing.T) {
	var req ClaudeRequest
	require.NoError(t, kitutil.UnmarshalJsonStr(`{"messages":[{"role":"user","content":[
        {"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}},
        {"type":"tool_result","tool_use_id":"a","content":[
            {"type":"text","text":"开头"},
            {"type":"image","source":{"type":"base64","media_type":"image/jpeg","data":"ZGVm"}},
            {"type":"text","text":"结尾"},
            {"type":"image","source":{"type":"url","url":"https://example.org/result.png"}},
            {"type":"custom","details":{"count":2}}]},
        {"type":"tool_result","tool_use_id":"b","content":[
            {"type":"image","source":{"type":"base64","media_type":"image/png","data":"Z2hp"}}]}
    ]}]}`, &req))
	before, err := kitutil.Marshal(req)
	require.NoError(t, err)
	meta := req.GetTokenCountMeta()
	require.Len(t, meta.Files, 4)
	for i, raw := range []string{"YWJj", "ZGVm", "https://example.org/result.png", "Z2hp"} {
		file := meta.Files[i]
		require.NotNil(t, file.Source)
		assert.Equal(t, types.FileTypeImage, file.FileType)
		assert.Equal(t, raw, file.Source.GetRawData())
		assert.NotContains(t, meta.CombineText, raw)
	}
	assert.True(t, meta.Files[2].Source.IsURL())
	require.IsType(t, &types.Base64Source{}, meta.Files[1].Source)
	assert.Equal(t, "image/jpeg", meta.Files[1].Source.(*types.Base64Source).MimeType)
	assert.Equal(t, 1, strings.Count(meta.CombineText, "开头"))
	assert.Contains(t, meta.CombineText, "结尾")
	assert.Contains(t, meta.CombineText, `"details":{"count":2}`)
	after, err := kitutil.Marshal(req)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}

func TestClaudeToolResultNonImageEstimates(t *testing.T) {
	for _, content := range []string{`"普通结果"`, `{"data":"YWJj","x":1}`, `[{"text":"普通文本","type":"text"}]`, `[]`} {
		t.Run(content, func(t *testing.T) {
			var req ClaudeRequest
			require.NoError(t, kitutil.UnmarshalJsonStr(`{"messages":[{"role":"user","content":[{"type":"tool_result","content":`+content+`}]}]}`, &req))
			meta := req.GetTokenCountMeta()
			assert.Empty(t, meta.Files)
			assert.Equal(t, "user\n"+content, meta.CombineText)
		})
	}
}

func TestClaudeToolImagePayloadLengthDoesNotChangeText(t *testing.T) {
	var texts []string
	for _, n := range []int{1, 65536} {
		req := ClaudeRequest{Messages: []ClaudeMessage{{Role: "user", Content: []ClaudeMediaMessage{{
			Type: "tool_result", ToolUseId: "r", Content: []ClaudeMediaMessage{{
				Type: "image", Source: &ClaudeMessageSource{Type: "base64", MediaType: "image/png", Data: strings.Repeat("YWJj", n)},
			}},
		}}}}}
		meta := req.GetTokenCountMeta()
		require.Len(t, meta.Files, 1)
		texts = append(texts, meta.CombineText)
	}
	assert.Equal(t, texts[0], texts[1])
	assert.Equal(t, "user", texts[0])
}
