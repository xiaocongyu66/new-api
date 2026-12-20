package gemini

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/internal/constant"
	relaycommon "github.com/QuantumNous/new-api/internal/relay/common"
	"github.com/QuantumNous/new-api/internal/transport/fiberadapter"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func geminiFailureInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		RelayFormat:     types.RelayFormatOpenAI,
		OriginModelName: "gemini-3-flash-preview",
		IsStream:        true,
		ChannelMeta: &relaycommon.ChannelMeta{
			UpstreamModelName: "gemini-3-flash-preview",
		},
	}
}

func geminiStreamResponse(body string) *http.Response {
	return &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}
}

func TestGeminiChatHandlerEmptyCandidatesSettlesWithUsage(t *testing.T) {
	cc, recorder := fiberadapter.NewSyntheticContext(httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	info := geminiFailureInfo()
	info.RelayFormat = types.RelayFormatOpenAI
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"candidates":[],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":0,"totalTokenCount":100}}`)),
	}

	usage, apiErr := GeminiChatHandler(cc, info, resp)

	require.Nil(t, apiErr, "an empty Gemini 200 reply settles through the empty-response multiplier")
	require.NotNil(t, usage)
	assert.Equal(t, 100, usage.PromptTokens)
	assert.Equal(t, 0, usage.CompletionTokens)
	assert.Equal(t, http.StatusOK, recorder.Code)
	assert.Contains(t, recorder.Body.String(), `"choices":[]`)
}

func TestGeminiChatHandlerBlockedPromptReturnsError(t *testing.T) {
	cc, recorder := fiberadapter.NewSyntheticContext(httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"candidates":[],"promptFeedback":{"blockReason":"SAFETY"}}`)),
	}

	usage, apiErr := GeminiChatHandler(cc, geminiFailureInfo(), resp)

	require.NotNil(t, apiErr)
	assert.Nil(t, usage)
	assert.Equal(t, types.ErrorCodePromptBlocked, apiErr.GetErrorCode())
	assert.Empty(t, recorder.Body.String())
}

func TestGeminiChatHandlerUpstreamErrorBodyReturnsError(t *testing.T) {
	cc, _ := fiberadapter.NewSyntheticContext(httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(`{"error":{"code":429,"message":"quota exceeded"}}`)),
	}

	usage, apiErr := GeminiChatHandler(cc, geminiFailureInfo(), resp)

	require.NotNil(t, apiErr)
	assert.Nil(t, usage)
	assert.Equal(t, http.StatusTooManyRequests, apiErr.StatusCode)
	assert.Contains(t, apiErr.Error(), "quota exceeded")
}

func TestGeminiTextGenerationHandlerUpstreamErrorBodyReturnsError(t *testing.T) {
	cc, _ := fiberadapter.NewSyntheticContext(httptest.NewRequest(http.MethodPost, "/v1beta/models/gemini-3-flash-preview:generateContent", nil))
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(bytes.NewReader([]byte(`{"error":{"code":503,"message":"overloaded"}}`))),
	}

	usage, apiErr := GeminiTextGenerationHandler(cc, geminiFailureInfo(), resp)

	require.NotNil(t, apiErr)
	assert.Nil(t, usage)
	assert.Equal(t, http.StatusServiceUnavailable, apiErr.StatusCode)
}

func TestGeminiStreamHandlerFailureBeforeOutputReturnsError(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	cc, _ := fiberadapter.NewSyntheticContext(httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	info := geminiFailureInfo()
	resp := geminiStreamResponse(
		"data: {\"error\":{\"code\":500,\"message\":\"upstream broke\"}}\n\n",
	)

	usage, apiErr := GeminiChatStreamHandler(cc, info, resp)

	require.NotNil(t, apiErr)
	assert.Nil(t, usage)
	assert.Contains(t, apiErr.Error(), "upstream broke")
}

func TestGeminiStreamHandlerFailureAfterOutputMarksUpstreamCut(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	cc, _ := fiberadapter.NewSyntheticContext(httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	info := geminiFailureInfo()
	resp := geminiStreamResponse(
		"data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"partial\"}]}}]}\n\n" +
			"data: {\"error\":{\"code\":500,\"message\":\"upstream broke\"}}\n\n",
	)

	usage, apiErr := GeminiChatStreamHandler(cc, info, resp)

	require.Nil(t, apiErr, "delivered output settles as an upstream cut")
	require.NotNil(t, usage)
	assert.Greater(t, usage.CompletionTokens, 0)
	assert.Equal(t, "upstream", info.StreamCutOverride)
	assert.True(t, info.StreamSawTextContent)
}

func TestGeminiStreamHandlerMalformedChunkBeforeOutputReturnsError(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	cc, _ := fiberadapter.NewSyntheticContext(httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	info := geminiFailureInfo()
	resp := geminiStreamResponse("data: {not-json\n\n")

	usage, apiErr := GeminiChatStreamHandler(cc, info, resp)

	require.NotNil(t, apiErr)
	assert.Nil(t, usage)
}

func TestGeminiStreamHandlerMalformedChunkAfterOutputMarksUpstreamCut(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	cc, _ := fiberadapter.NewSyntheticContext(httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil))
	info := geminiFailureInfo()
	resp := geminiStreamResponse(
		"data: {\"candidates\":[{\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"partial\"}]}}]}\n\n" +
			"data: {not-json\n\n",
	)

	usage, apiErr := GeminiChatStreamHandler(cc, info, resp)

	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	assert.Equal(t, "upstream", info.StreamCutOverride)
	assert.True(t, info.StreamSawTextContent)
}
