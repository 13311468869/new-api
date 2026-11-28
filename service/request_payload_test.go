package service

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	relaycommon "github.com/QuantumNous/new-api/relay/common"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newRequestPayloadTestContext(t *testing.T, body, contentType string) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = req
	return c
}

func testRelayInfo() *relaycommon.RelayInfo {
	return &relaycommon.RelayInfo{
		UserId:          9,
		TokenId:         12,
		OriginModelName: "gpt-4o",
		IsStream:        true,
		ChannelMeta:     &relaycommon.ChannelMeta{ChannelId: 4},
	}
}

func TestBuildRequestPayloadRowKeepsJSONBody(t *testing.T) {
	body := `{"model":"gpt-4o","messages":[{"role":"user","content":"你好"}]}`
	c := newRequestPayloadTestContext(t, body, "application/json; charset=utf-8")

	row := buildRequestPayloadRow(c, testRelayInfo())
	require.NotNil(t, row)
	assert.Equal(t, body, row.Body)
	assert.EqualValues(t, len(body), row.BodyBytes)
	assert.False(t, row.Truncated)
	assert.Empty(t, row.BodyOmittedReason)
	assert.Equal(t, "gpt-4o", row.ModelName)
	assert.True(t, row.IsStream)
	assert.Equal(t, "/v1/chat/completions", row.RequestPath)
}

func TestBuildRequestPayloadRowTruncatesAtConfiguredLimit(t *testing.T) {
	t.Setenv("REQUEST_PAYLOAD_MAX_BYTES", "16")
	body := strings.Repeat("a", 64)
	c := newRequestPayloadTestContext(t, body, "application/json")

	row := buildRequestPayloadRow(c, testRelayInfo())
	require.NotNil(t, row)
	assert.True(t, row.Truncated, "超过上限必须标记截断")
	assert.Len(t, row.Body, 16)
	assert.EqualValues(t, 64, row.BodyBytes)
}

func TestBuildRequestPayloadRowSkipsBinaryUploads(t *testing.T) {
	c := newRequestPayloadTestContext(t, "------boundary--", "multipart/form-data; boundary=----boundary")

	row := buildRequestPayloadRow(c, testRelayInfo())
	require.NotNil(t, row)
	assert.Empty(t, row.Body)
	assert.Equal(t, "binary_content_type", row.BodyOmittedReason)
	assert.NotZero(t, row.BodyBytes)
}

func TestIsBinaryContentType(t *testing.T) {
	assert.True(t, isBinaryContentType("multipart/form-data; boundary=x"))
	assert.True(t, isBinaryContentType("application/octet-stream"))
	assert.True(t, isBinaryContentType("image/png"))
	assert.False(t, isBinaryContentType("application/json"))
	assert.False(t, isBinaryContentType("text/event-stream"))
}

// 回归：ChannelMeta 尚未初始化时（渠道选择之前）绝不能因解引用 nil 而 panic，
// 否则可观测性功能会把正常转发请求打成 500。
func TestBuildRequestPayloadRowWithoutChannelMetaDoesNotPanic(t *testing.T) {
	c := newRequestPayloadTestContext(t, `{"model":"gpt-4o"}`, "application/json")
	info := &relaycommon.RelayInfo{
		UserId:          9,
		TokenId:         12,
		OriginModelName: "gpt-4o",
	}

	assert.NotPanics(t, func() {
		row := buildRequestPayloadRow(c, info)
		require.NotNil(t, row)
		assert.Equal(t, 0, row.ChannelId)
		assert.Equal(t, "gpt-4o", row.ModelName)
	})
}

func TestRecordRequestPayloadWithoutChannelMetaDoesNotPanic(t *testing.T) {
	c := newRequestPayloadTestContext(t, `{"model":"gpt-4o"}`, "application/json")
	info := &relaycommon.RelayInfo{UserId: 9, TokenId: 12, OriginModelName: "gpt-4o"}

	assert.NotPanics(t, func() {
		RecordRequestPayload(c, info)
	})
}
