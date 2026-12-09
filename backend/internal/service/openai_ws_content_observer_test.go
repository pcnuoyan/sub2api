package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestRequestContentPassthroughObservesFinalClientBytes(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	upstream := newStagedPassthroughConn()
	upstream.Send(`{"type":"response.output_text.delta","delta":"可见回复"}`)
	upstream.Send(`{"type":"response.completed","response":{"id":"r1","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`)
	observed := make(chan string, 2)
	server, serverErr := startPassthroughLifecycleServerWithHooks(t, ctx, newPassthroughLifecycleService(passthroughLifecycleConfig(), upstream), passthroughLifecycleAccount(), func(*gin.Context) *OpenAIWSIngressHooks {
		return &OpenAIWSIngressHooks{ClientMessage: func(p []byte) { observed <- string(p) }}
	})
	defer server.Close()
	client := dialPassthroughLifecycleClient(t, server)
	defer client.CloseNow()
	for i := 0; i < 2; i++ {
		actual, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
		require.NoError(t, err)
		select {
		case got := <-observed:
			require.Equal(t, string(actual), got)
		case <-time.After(3 * time.Second):
			t.Fatal("missing successful write callback")
		}
	}
	cancel()
	_ = client.CloseNow()
	select {
	case <-serverErr:
	case <-time.After(3 * time.Second):
		t.Fatal("relay did not stop")
	}
}

func TestRequestContentFrameWriteFailureIsNotObserved(t *testing.T) {
	result := make(chan error, 1)
	observed := make(chan struct{}, 1)
	failWrite := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := coderws.Accept(w, r, nil)
		if err != nil {
			result <- err
			return
		}
		defer conn.CloseNow()
		frame := &openAIWSClientFrameConn{conn: conn, observeClientMessage: func([]byte) { observed <- struct{}{} }}
		<-failWrite
		_ = conn.CloseNow()
		result <- frame.WriteFrame(context.Background(), coderws.MessageText, []byte(`{"type":"response.completed"}`))
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, _, err := coderws.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	close(failWrite)
	require.NoError(t, err)
	defer client.CloseNow()
	select {
	case err := <-result:
		require.Error(t, err)
	case <-ctx.Done():
		t.Fatal("write did not finish")
	}
	select {
	case <-observed:
		t.Fatal("failed write was observed")
	default:
	}
}
