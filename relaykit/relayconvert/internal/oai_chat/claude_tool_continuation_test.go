package oaichat

import (
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/convmeta"
	"github.com/QuantumNous/new-api/relaykit/relayconvert/kitutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClaudeToolContinuationWithReasoning(t *testing.T) {
	for _, tc := range []struct {
		name                           string
		omit, finalize, finishTogether bool
	}{
		{name: "usage last"}, {name: "hidden", omit: true}, {name: "explicit finalize", finalize: true}, {name: "finish with arguments", finishTogether: true},
		{name: "hidden and finish with arguments", omit: true, finishTogether: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			info := &convmeta.Values{ChannelMetaAttached: true, UpstreamModelName: "kimi-k3.2-flash", Options: &convmeta.Options{Claude: convmeta.ClaudeOptions{OmitThinking: tc.omit}}}
			frames := []string{
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"r","function":{"name":"Read","arguments":"{"}}]}}]}`,
				`{"choices":[{"delta":{"reasoning_content":"a","tool_calls":[{"index":0,"function":{"arguments":"\"n\":"}}]}}]}`,
				`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"1}"}}]}}]}`,
			}
			if tc.finishTogether {
				frames[2] = `{"choices":[{"delta":{"reasoning_content":"b","tool_calls":[{"index":0,"function":{"arguments":"1}"}}]},"finish_reason":"tool_calls"}]}`
				if tc.omit {
					frames[2] = strings.Replace(frames[2], `"reasoning_content":"b",`, "", 1)
				}
			} else if !tc.finalize {
				frames = append(frames, `{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`)
			}
			if !tc.finalize {
				frames = append(frames, `{"choices":[],"usage":{"prompt_tokens":15,"completion_tokens":4}}`)
			}
			var events []*dto.ClaudeResponse
			for _, s := range frames {
				var chunk dto.ChatCompletionsStreamResponse
				require.NoError(t, kitutil.UnmarshalJsonStr(s, &chunk))
				info.IncrSendResponseCount()
				events = append(events, StreamResponseOpenAI2Claude(&chunk, info)...)
			}
			if tc.finalize {
				events = append(events, FinalizeStreamResponseOpenAI2Claude(info)...)
			}
			var args, thought strings.Builder
			open := map[int]string{}
			stops := 0
			for _, ev := range events {
				index := ev.GetIndex()
				switch ev.Type {
				case "content_block_start":
					require.NotContains(t, open, index)
					open[index] = ev.ContentBlock.Type
				case "content_block_delta":
					switch ev.Delta.Type {
					case "input_json_delta":
						require.Equal(t, "tool_use", open[index], "参数续片必须归入原工具块")
						assert.Equal(t, 0, index)
						args.WriteString(*ev.Delta.PartialJson)
					case "thinking_delta":
						require.Equal(t, "thinking", open[index])
						thought.WriteString(*ev.Delta.Thinking)
					}
				case "content_block_stop":
					require.Contains(t, open, index)
					delete(open, index)
				case "message_stop":
					stops++
				}
			}
			assert.Empty(t, open)
			assert.Equal(t, 1, stops)
			assert.JSONEq(t, `{"n":1}`, args.String())
			want := "a"
			if tc.finishTogether {
				want = "ab"
			}
			if tc.omit {
				want = ""
			}
			assert.Equal(t, want, thought.String())
			assert.Empty(t, FinalizeStreamResponseOpenAI2Claude(info))
		})
	}
}
