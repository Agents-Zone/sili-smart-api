package service

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const toolPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="

type toolImageTransport struct {
	calls  int
	failed bool
}

func (tr *toolImageTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	tr.calls++
	if tr.failed {
		return nil, errors.New("模拟图片服务不可用")
	}
	image, _ := base64.StdEncoding.DecodeString(toolPNG)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(image)), Header: http.Header{"Content-Type": []string{"image/png"}}, Request: req}, nil
}
func TestClaudeRemoteToolImages(t *testing.T) {
	configureSSRFTestFetchSetting(t)
	old, ct, gm, limit := ssrfProtectedHTTPClient, constant.CountToken, constant.GetMediaToken, constant.MaxFileDownloadMB
	t.Cleanup(func() {
		ssrfProtectedHTTPClient, constant.CountToken, constant.GetMediaToken, constant.MaxFileDownloadMB = old, ct, gm, limit
	})
	constant.CountToken, constant.GetMediaToken, constant.MaxFileDownloadMB = true, true, 1
	for _, tc := range []struct {
		name, model              string
		failed                   bool
		estimateCalls, wireCalls int
		inline                   bool
	}{
		{"fixed estimate", "other-model", true, 0, 0, false},
		{"inline at conversion", "kimi-k3.2-flash", false, 0, 1, true},
		{"inline failed", "kimi-k3.2-flash", true, 0, 1, true},
		{"dimension estimate", "gpt-4o", false, 1, 1, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr := &toolImageTransport{failed: tc.failed}
			ssrfProtectedHTTPClient = &http.Client{Transport: tr}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			defer CleanupFileSources(c)
			common.SetContextKey(c, constant.ContextKeyOriginalModel, tc.model)
			info := &relaycommon.RelayInfo{RelayFormat: types.RelayFormatClaude, IsStream: true, ChannelMeta: &relaycommon.ChannelMeta{ChannelType: constant.ChannelTypeOpenAI, UpstreamModelName: tc.model}}
			const url = "https://93.184.216.34/image.png?sign=temporary"
			image := dto.ClaudeMediaMessage{Type: "image", Source: &dto.ClaudeMessageSource{Type: "url", Url: url}}
			req := &dto.ClaudeRequest{Model: tc.model, Messages: []dto.ClaudeMessage{{Role: "user", Content: []dto.ClaudeMediaMessage{{Type: "tool_result", ToolUseId: "read1", Name: "Read", Content: []dto.ClaudeMediaMessage{image, image}}}}}}
			count, err := EstimateRequestToken(c, req.GetTokenCountMeta(), info)
			assert.NoError(t, err)
			assert.Equal(t, tc.estimateCalls, tr.calls)
			if tc.estimateCalls == 0 {
				assert.Equal(t, CountTextToken("user", tc.model)+2*520, count)
			}
			out, err := ConvertRequest(c, info, types.RelayFormatOpenAI, req)
			assert.Equal(t, tc.wireCalls, tr.calls)
			if tc.inline && tc.failed {
				require.Error(t, err)
				assert.NotContains(t, err.Error(), "temporary")
				return
			}
			require.NoError(t, err)
			wire, err := common.Marshal(out.Value)
			require.NoError(t, err)
			if tc.inline {
				assert.NotContains(t, string(wire), url)
				assert.Equal(t, 2, bytes.Count(wire, []byte("data:image/png;base64,"+toolPNG)))
			} else {
				assert.Equal(t, 2, bytes.Count(wire, []byte(url)))
			}
		})
	}
}
