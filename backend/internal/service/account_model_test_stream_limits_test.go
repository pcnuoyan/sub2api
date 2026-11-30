//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// modelTestTextDelta 构造包含实际正文的 Responses 事件，所有输入都在内存中生成。
func modelTestTextDelta(text string) string {
	body, _ := json.Marshal(map[string]string{"type": "response.output_text.delta", "delta": text})
	return "data: " + string(body) + "\n\n"
}

const modelTestCompletedEvent = "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n"

// TestAccountModelTestRawStreamOverheadDoesNotLimitAnswer 验证心跳、推理及大量碎片的累计封装不再限制有效回答。
func TestAccountModelTestRawStreamOverheadDoesNotLimitAnswer(t *testing.T) {
	reasoning := `data: {"type":"response.reasoning_text.delta","delta":"` + strings.Repeat("r", 4096) + "\"}\n\n"
	for _, test := range []struct {
		name, stream, answer string
	}{
		{"heartbeats", strings.Repeat(": heartbeat\n", (3<<20)/12) + modelTestResponsesOK, "answer"},
		{"reasoning events", strings.Repeat(reasoning, 800) + modelTestResponsesOK, "answer"},
		{"tiny content events", strings.Repeat(modelTestTextDelta("x"), 100000) + modelTestCompletedEvent, strings.Repeat("x", 100000)},
	} {
		t.Run(test.name, func(t *testing.T) {
			require.Greater(t, len(test.stream), 2<<20)
			svc, _, _ := modelTestFixture(modelTestAccount(PlatformOpenAI), test.stream)
			result, err := svc.RunModelTestBackground(context.Background(), 900, "gpt-6-astra", "prompt", "ultra")
			require.NoError(t, err)
			require.Equal(t, "success", result.Status, result.ErrorMessage)
			require.Equal(t, test.answer, result.ResponseText)
		})
	}
}

// modelTestReadWithTrailingError 模拟最后一次读取同时返回有效字节和连接错误。
type modelTestReadWithTrailingError struct {
	data string
}

func (r *modelTestReadWithTrailingError) Read(p []byte) (int, error) {
	if r.data == "" {
		return 0, io.ErrUnexpectedEOF
	}
	n := copy(p, r.data)
	r.data = r.data[n:]
	if r.data == "" {
		return n, io.ErrUnexpectedEOF
	}
	return n, nil
}

// TestAccountModelTestCompletionIgnoresUnrelatedTail 完成帧之后的垃圾、超长尾部或预读错误不能推翻成功终态。
func TestAccountModelTestCompletionIgnoresUnrelatedTail(t *testing.T) {
	for _, test := range []struct {
		name string
		body io.ReadCloser
	}{
		{"large tail", io.NopCloser(strings.NewReader(modelTestResponsesOK + strings.Repeat("x", accountModelTestMaxEventBytes+1024)))},
		{"read ahead error", io.NopCloser(&modelTestReadWithTrailingError{data: modelTestResponsesOK + "ignored tail"})},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc, upstream, _ := modelTestFixture(modelTestAccount(PlatformOpenAI), "")
			upstream.resp.Body = test.body
			result, err := svc.RunModelTestBackground(context.Background(), 900, "gpt-6-astra", "prompt", "ultra")
			require.NoError(t, err)
			require.Equal(t, "success", result.Status, result.ErrorMessage)
			require.Equal(t, "answer", result.ResponseText)
		})
	}
}

// TestAccountModelTestEventMemoryBound 限制单行事件和跨 data 行的未闭合 JSON，超限时仍保留此前正文。
func TestAccountModelTestEventMemoryBound(t *testing.T) {
	longLine := "data: {\"type\":\"ignored\",\"value\":\"" + strings.Repeat("x", accountModelTestMaxEventBytes) + "\"}\n\n"
	multiLine := "data: {\"value\":[\n" + strings.Repeat("data: \""+strings.Repeat("x", 1<<20)+"\",\n", 17)
	for _, test := range []struct {
		name, body, wantError string
	}{
		{"single event", longLine, "SSE 单事件超过 16 MiB"},
		{"multiline event", multiLine, "SSE 单事件超过 16 MiB"},
		{"unfinished JSON", "data: {\"value\":", "SSE 事件 JSON 未完整结束"},
	} {
		t.Run(test.name, func(t *testing.T) {
			svc, _, _ := modelTestFixture(modelTestAccount(PlatformOpenAI), modelTestTextDelta("partial")+test.body)
			result, err := svc.RunModelTestBackground(context.Background(), 900, "gpt-6-astra", "prompt", "ultra")
			require.NoError(t, err)
			require.Equal(t, "failed", result.Status)
			require.Contains(t, result.ErrorMessage, test.wantError)
			require.Equal(t, "partial", result.ResponseText)
		})
	}
}

// TestAccountModelTestLargeHTMLPersistsAndImports 验证超过旧 128 KiB 阈值的完整 SVG 可成功保存及导入。
func TestAccountModelTestLargeHTMLPersistsAndImports(t *testing.T) {
	html := "<!doctype html><html><body><svg xmlns=\"http://www.w3.org/2000/svg\"><text>" + strings.Repeat("x", 256<<10) + "</text></svg></body></html>"
	executor, _, _ := modelTestFixture(modelTestAccount(PlatformOpenAI), modelTestTextDelta(html)+modelTestCompletedEvent)
	repo := newModelTestMemoryRepo()
	svc := newModelTestService(t, repo, executor.RunModelTestBackground)
	in := modelTestInput(900)
	in.ModelID, in.PromptKey, in.ReasoningEffort = "gpt-6-astra", "pelican", "ultra"
	_, err := svc.Create(context.Background(), 1, in)
	require.NoError(t, err)
	waitModelTestIdle(t, svc)
	results, err := svc.ListResults(context.Background(), 1)
	require.NoError(t, err)
	require.Len(t, results.Results, 1)
	require.Equal(t, "success", results.Results[0].Status, results.Results[0].ErrorMessage)
	require.Equal(t, html, results.Results[0].ResponseText)
	require.True(t, results.Results[0].Persisted)
	imported, err := svc.Import(context.Background(), 2, results.Results)
	require.NoError(t, err)
	require.Equal(t, html, imported.Results[0].ResponseText)
	tooLarge := imported.Results[0]
	tooLarge.ResponseText = strings.Repeat("x", AccountModelTestMaxResponse+1)
	_, err = svc.Import(context.Background(), 2, []AccountModelTestJob{tooLarge})
	require.Error(t, err, "导入正文与任务保存必须使用相同边界")
}

// TestAccountModelTestAnswerOverflowCancelsWithUTF8Prefix 验证正文超限会取消仍未结束的读取，并保留完整 UTF-8 前缀。
func TestAccountModelTestAnswerOverflowCancelsWithUTF8Prefix(t *testing.T) {
	reader, writer := io.Pipe()
	defer writer.Close()
	svc, upstream, _ := modelTestFixture(modelTestAccount(PlatformOpenAI), "")
	upstream.resp.Body = reader
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resultCh := make(chan *ScheduledTestResult, 1)
	go func() {
		result, _ := svc.RunModelTestBackground(ctx, 900, "gpt-6-astra", "prompt", "ultra")
		resultCh <- result
	}()
	text := strings.Repeat("糖", AccountModelTestMaxResponse/3+10)
	_, writeErr := io.WriteString(writer, modelTestTextDelta(text))
	require.True(t, writeErr == nil || errors.Is(writeErr, io.ErrClosedPipe))
	select {
	case result := <-resultCh:
		require.Equal(t, "failed", result.Status)
		require.Contains(t, result.ErrorMessage, "回答正文超过 2 MiB")
		require.NotContains(t, result.ErrorMessage, "canceled")
		require.True(t, utf8.ValidString(result.ResponseText))
		require.Equal(t, strings.Repeat("糖", AccountModelTestMaxResponse/3), result.ResponseText)
	case <-time.After(2 * time.Second):
		t.Fatal("正文超限后仍等待上游完成")
	}
}

// TestAccountModelTestNonStreamAndPromptBounds 区分非流式响应上限与输入提示词上限。
func TestAccountModelTestNonStreamAndPromptBounds(t *testing.T) {
	account := modelTestAccount(PlatformAnthropic)
	account.Type = AccountTypeBedrock
	account.Credentials["auth_mode"] = "apikey"
	account.Credentials["region"] = "us-east-1"
	body := `{"type":"message","content":[{"type":"text","text":"answer"}],"stop_reason":"end_turn"}` + strings.Repeat(" ", 3<<20)
	svc, _, _ := modelTestFixture(account, body)
	result, err := svc.RunModelTestBackground(context.Background(), 900, "claude-sonnet-4-6", "prompt", "")
	require.NoError(t, err)
	require.Equal(t, "success", result.Status, result.ErrorMessage)
	svc, upstream, _ := modelTestFixture(modelTestAccount(PlatformOpenAI), "")
	result, err = svc.RunModelTestBackground(context.Background(), 900, "gpt-6-astra", strings.Repeat("x", AccountModelTestMaxPrompt+1), "ultra")
	require.NoError(t, err)
	require.Equal(t, "failed", result.Status)
	require.Contains(t, result.ErrorMessage, "提示词超过 16 KiB")
	require.Empty(t, upstream.requests)
}

// TestAccountModelTestCollectorRespectsSuppression 确认结构化收集仍服从旧通道的中间完成事件抑制逻辑。
func TestAccountModelTestCollectorRespectsSuppression(t *testing.T) {
	recorder := &accountModelTestRecorder{header: make(http.Header)}
	opts := &accountModelTestOptions{recorder: recorder}
	c, _ := gin.CreateTestContext(recorder)
	c.Request = (&http.Request{}).WithContext(context.WithValue(context.Background(), accountModelTestContextKey{}, opts))
	c.Set(accountTestSuppressCompletionContextKey, true)
	svc := &AccountTestService{}
	svc.sendEvent(c, TestEvent{Type: "content", Text: "answer"})
	svc.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	require.False(t, recorder.snapshot().complete)
	c.Set(accountTestSuppressCompletionContextKey, false)
	svc.sendEvent(c, TestEvent{Type: "test_complete", Success: true})
	snapshot := recorder.snapshot()
	require.True(t, snapshot.complete)
	require.Equal(t, "answer", snapshot.text)
}
