package service

import (
	"context"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// TestRequestContentPassthroughRetainsOriginalEffortAcrossTurns 验证真实下游 WebSocket 的后续轮留存原帧，策略审核与上游仍使用降档后的参数。
func TestRequestContentPassthroughRetainsOriginalEffortAcrossTurns(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, messageType := range []coderws.MessageType{coderws.MessageText, coderws.MessageBinary} {
		name := "文本帧"
		if messageType == coderws.MessageBinary {
			name = "二进制帧"
		}
		t.Run(name, func(t *testing.T) {
			controlCtx, cancelControl := context.WithCancelCause(context.Background())
			defer cancelControl(context.Canceled)
			upstream := newStagedPassthroughConn()
			type observedRequest struct {
				hook, payload, model string
				turn                 int
			}
			observed := make(chan observedRequest, 4)
			server, serverErr := startPassthroughLifecycleServerWithHooks(t, controlCtx,
				newPassthroughLifecycleService(passthroughLifecycleConfig(), upstream),
				passthroughLifecycleAccount(), func(*gin.Context) *OpenAIWSIngressHooks {
					return &OpenAIWSIngressHooks{
						MaxReasoningEffort:          "low",
						MaxReasoningEffortOverLimit: ReasoningEffortOverLimitDowngrade,
						BeforeRequest: func(turn int, payload []byte, model string) error {
							observed <- observedRequest{"before_request", string(payload), model, turn}
							return nil
						},
						ClientRequest: func(turn int, payload []byte, model string) {
							observed <- observedRequest{"client_request", string(payload), model, turn}
						},
					}
				})
			defer server.Close()
			client := dialPassthroughLifecycleClientWithPayload(t, server, `{"type":"response.create","model":"gpt-5.1","reasoning":{"effort":"high"},"input":"first-turn"}`)
			defer func() { _ = client.CloseNow() }()

			firstRequest := requirePassthroughUpstreamWrite(t, upstream, 3*time.Second)
			require.Equal(t, "low", gjson.GetBytes(firstRequest, "reasoning.effort").String())
			upstream.Send(`{"type":"response.completed","response":{"id":"resp_content_first","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`)
			firstReply, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
			require.NoError(t, err)
			require.Equal(t, "resp_content_first", gjson.GetBytes(firstReply, "response.id").String())

			secondBody := `{"type":"response.create","model":"gpt-5.1","previous_response_id":"resp_content_first","reasoning":{"effort":"high"},"input":"second-turn"}`
			writeCtx, cancelWrite := context.WithTimeout(context.Background(), 3*time.Second)
			err = client.Write(writeCtx, messageType, []byte(secondBody))
			cancelWrite()
			require.NoError(t, err)
			secondRequest := requirePassthroughUpstreamWrite(t, upstream, 3*time.Second)
			require.Equal(t, "low", gjson.GetBytes(secondRequest, "reasoning.effort").String(), "实际转发必须继续遵守推理档位限制")
			require.Equal(t, "second-turn", gjson.GetBytes(secondRequest, "input").String())

			for _, expectedHook := range []string{"before_request", "client_request"} {
				select {
				case got := <-observed:
					require.Equal(t, expectedHook, got.hook)
					require.Equal(t, 2, got.turn)
					require.Equal(t, "gpt-5.1", got.model)
					if got.hook == "client_request" {
						require.Equal(t, secondBody, got.payload, "内容采集必须得到逐字相同的客户端原帧")
						require.Equal(t, "high", gjson.Get(got.payload, "reasoning.effort").String())
					} else {
						require.Equal(t, "low", gjson.Get(got.payload, "reasoning.effort").String(), "既有安全审核钩子的策略后报文契约不能改变")
					}
				case <-time.After(3 * time.Second):
					t.Fatalf("后续轮没有触发 %s 钩子", expectedHook)
				}
			}
			select {
			case duplicate := <-observed:
				t.Fatalf("同一后续轮重复触发请求观察：%s", duplicate.hook)
			default:
			}

			upstream.Send(`{"type":"response.completed","response":{"id":"resp_content_second","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`)
			secondReply, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
			require.NoError(t, err)
			require.Equal(t, "resp_content_second", gjson.GetBytes(secondReply, "response.id").String())
			require.NoError(t, client.Close(coderws.StatusNormalClosure, "done"))
			select {
			case err := <-serverErr:
				require.NoError(t, err)
			case <-time.After(3 * time.Second):
				t.Fatal("多轮 WebSocket 测试未正常结束")
			}
		})
	}
}
