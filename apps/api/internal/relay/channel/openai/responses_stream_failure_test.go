package openai

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/QuantumNous/new-api/internal/common"
	"github.com/QuantumNous/new-api/internal/constant"
	relaycommon "github.com/QuantumNous/new-api/internal/relay/common"
	"github.com/QuantumNous/new-api/internal/transport/fiberadapter"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var responsesTestTokenEncoders sync.Once

func runResponsesFailureStream(t *testing.T, events ...string) (*relaycommon.RelayInfo, *dto.Usage, int) {
	t.Helper()
	responsesTestTokenEncoders.Do(relaycommon.InitTokenEncoders)
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	cc, _ := fiberadapter.NewSyntheticContext(httptest.NewRequest(http.MethodPost, "/v1/responses", nil))
	cc.Set(common.RequestIdKey, t.Name())
	info := &relaycommon.RelayInfo{
		OriginModelName: "gpt-5.1",
		DisablePing:     true,
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.1"},
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: make(map[string]*relaycommon.BuildInToolInfo),
		},
	}
	var body strings.Builder
	for _, event := range events {
		body.WriteString("data: ")
		body.WriteString(event)
		body.WriteString("\n\n")
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader(body.String())),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}

	usage, apiErr := OaiResponsesStreamHandler(cc, info, resp)
	require.Nil(t, apiErr)
	require.NotNil(t, usage)
	return info, usage, usage.TotalTokens
}

func TestOaiResponsesStreamHandlerFailedEventBeforeOutputRefundsPath(t *testing.T) {
	info, usage, total := runResponsesFailureStream(t,
		`{"type":"response.failed","response":{"status":"failed","error":{"message":"upstream failed"}}}`)

	assert.Zero(t, total, "nothing delivered must settle at zero (refund)")
	assert.True(t, info.SettledUpstreamFailure)
	assert.True(t, info.StreamContentObserved)
	assert.False(t, info.StreamSawTextContent)
	assert.Zero(t, usage.CompletionTokens)
}

func TestOaiResponsesStreamHandlerFailedEventAfterOutputMarksUpstreamCut(t *testing.T) {
	info, usage, _ := runResponsesFailureStream(t,
		`{"type":"response.output_text.delta","delta":"partial answer"}`,
		`{"type":"response.failed","response":{"status":"failed"}}`)

	assert.Greater(t, usage.CompletionTokens, 0)
	assert.True(t, info.StreamSawTextContent)
	assert.Equal(t, "upstream", info.StreamCutOverride)
}

func TestOaiResponsesStreamHandlerMalformedEventBeforeOutput(t *testing.T) {
	oldTimeout := constant.StreamingTimeout
	constant.StreamingTimeout = 30
	t.Cleanup(func() { constant.StreamingTimeout = oldTimeout })

	cc, _ := fiberadapter.NewSyntheticContext(httptest.NewRequest(http.MethodPost, "/v1/responses", nil))
	cc.Set(common.RequestIdKey, t.Name())
	info := &relaycommon.RelayInfo{
		OriginModelName: "gpt-5.1",
		DisablePing:     true,
		ChannelMeta:     &relaycommon.ChannelMeta{UpstreamModelName: "gpt-5.1"},
		ResponsesUsageInfo: &relaycommon.ResponsesUsageInfo{
			BuiltInTools: make(map[string]*relaycommon.BuildInToolInfo),
		},
	}
	resp := &http.Response{
		StatusCode: http.StatusOK,
		Body:       io.NopCloser(strings.NewReader("data: {broken\n\n")),
		Header:     http.Header{"Content-Type": []string{"text/event-stream"}},
	}

	usage, apiErr := OaiResponsesStreamHandler(cc, info, resp)

	require.NotNil(t, apiErr, "a malformed event before anything was sent must fail and refund")
	assert.Nil(t, usage)
	assert.False(t, info.SettledUpstreamFailure)
}

func TestOaiResponsesStreamHandlerFailedAfterCompleteKeepsFullCharge(t *testing.T) {
	info, usage, _ := runResponsesFailureStream(t,
		`{"type":"response.output_text.delta","delta":"complete answer"}`,
		`{"type":"response.completed","response":{"status":"completed","usage":{"input_tokens":10,"output_tokens":5,"total_tokens":15}}}`,
		`{"type":"response.failed","response":{"status":"failed"}}`)

	assert.False(t, info.SettledUpstreamFailure)
	assert.Empty(t, info.StreamCutOverride)
	assert.Equal(t, 15, usage.TotalTokens)
}
