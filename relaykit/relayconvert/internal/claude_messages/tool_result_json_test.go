package claudemessages

import (
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChatToolResultJSON(t *testing.T) {
	const image = `{"type":"image","source":{"type":"base64","media_type":"image/png","data":"YWJj"}}`
	for _, tt := range []struct {
		name, content, want string
		image               bool
	}{
		{"object", `{"status":"ok","value":{"n":42}}`, "", false},
		{"values", `[1,"x",null,true,{"key":1}]`, "", false},
		{"extensions", `[{"type":"text","text":"ok","extra":{"id":1}},{"type":"custom","result":false}]`, "", false},
		{"single_image", image, `[{"type":"text","text":"[tool_result \"r\" image 1]"}]`, true},
		{"mixed", `[{"amount":12},` + image + `,false]`, `[{"amount":12},{"type":"text","text":"[tool_result \"r\" image 1]"},false]`, true},
		{"empty", "[]", "", false},
		{"null", "null", "", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var req dto.ClaudeRequest
			require.NoError(t, kitutil.UnmarshalJsonStr(`{"model":"gpt-4o","messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"r","content":`+tt.content+`}]}]}`, &req))
			got, err := ClaudeMessagesRequestToOpenAIChat(req, nil)
			require.NoError(t, err)
			require.NotEmpty(t, got.Messages)
			assert.Equal(t, "r", got.Messages[0].ToolCallId)
			want := tt.want
			if want == "" {
				want = tt.content
			}
			assert.JSONEq(t, want, got.Messages[0].StringContent())
			if !tt.image {
				require.Len(t, got.Messages, 1)
				return
			}
			require.Len(t, got.Messages, 2)
			parts := got.Messages[1].ParseContent()
			require.Len(t, parts, 2)
			require.NotNil(t, parts[1].GetImageMedia())
			assert.Equal(t, "data:image/png;base64,YWJj", parts[1].GetImageMedia().Url)
			meta := req.GetTokenCountMeta()
			assert.NotContains(t, meta.CombineText, "YWJj")
			assert.Len(t, meta.Files, 1)
		})
	}
}
