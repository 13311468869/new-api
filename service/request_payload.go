package service

import (
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/bytedance/gopkg/util/gopool"
	"github.com/gin-gonic/gin"
)

const defaultRequestPayloadMaxBytes int64 = 1 << 20 // 1 MiB

// requestPayloadMaxBytes 读取请求报文落库上限，支持 REQUEST_PAYLOAD_MAX_BYTES 覆盖。
func requestPayloadMaxBytes() int64 {
	raw := strings.TrimSpace(os.Getenv("REQUEST_PAYLOAD_MAX_BYTES"))
	if raw == "" {
		return defaultRequestPayloadMaxBytes
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 {
		return defaultRequestPayloadMaxBytes
	}
	return value
}

// isBinaryContentType 判断请求体是否为二进制/文件上传，这类报文只记元信息，不落原始内容。
func isBinaryContentType(contentType string) bool {
	lower := strings.ToLower(contentType)
	switch {
	case strings.Contains(lower, "multipart/"):
		return true
	case strings.Contains(lower, "application/octet-stream"):
		return true
	case strings.HasPrefix(lower, "image/"), strings.HasPrefix(lower, "audio/"), strings.HasPrefix(lower, "video/"):
		return true
	}
	return false
}

// RecordRequestPayload 记录客户请求报文，供日志详情排障，异步写库，不阻塞转发。
// 只记录真正进入转发流程的请求（调用点位于计费预扣之后）。
func RecordRequestPayload(c *gin.Context, relayInfo *relaycommon.RelayInfo) {
	if c == nil || c.Request == nil || relayInfo == nil {
		return
	}
	if relayInfo.RelayFormat == types.RelayFormatOpenAIRealtime {
		// Realtime 走 WebSocket，没有 HTTP 请求体。
		return
	}
	row := buildRequestPayloadRow(c, relayInfo)
	if row == nil {
		return
	}
	requestId := row.RequestId
	gopool.Go(func() {
		if err := model.CreateRelayRequestPayload(row); err != nil {
			// gin.Context 在请求结束后会被回收，异步分支只使用系统日志。
			common.SysError(common.LogText("failed to record request payload (request_id=%s): %s", requestId, err.Error()))
		}
	})
}

func buildRequestPayloadRow(c *gin.Context, relayInfo *relaycommon.RelayInfo) *model.RelayRequestPayload {
	row := &model.RelayRequestPayload{
		RequestId:   c.GetString(common.RequestIdKey),
		UserId:      relayInfo.UserId,
		TokenId:     relayInfo.TokenId,
		ChannelId:   relayInfo.ChannelId,
		ModelName:   relayInfo.OriginModelName,
		RequestPath: c.Request.URL.Path,
		Method:      c.Request.Method,
		ContentType: c.Request.Header.Get("Content-Type"),
		IsStream:    relayInfo.IsStream,
		CreatedAt:   common.GetTimestamp(),
	}

	storage, err := common.GetBodyStorage(c)
	if err != nil {
		row.BodyOmittedReason = "body_read_failed"
		return row
	}
	row.BodyBytes = storage.Size()
	if isBinaryContentType(row.ContentType) {
		row.BodyOmittedReason = "binary_content_type"
		return row
	}

	limit := requestPayloadMaxBytes()
	if row.BodyBytes > limit {
		row.Truncated = true
	}
	if limit > row.BodyBytes {
		limit = row.BodyBytes
	}
	if limit <= 0 {
		return row
	}

	reader, err := storage.NewReader()
	if err != nil {
		row.BodyOmittedReason = "body_read_failed"
		return row
	}
	defer func() { _ = reader.Close() }()

	buf := make([]byte, limit)
	n, err := io.ReadFull(reader, buf)
	if err != nil && err != io.ErrUnexpectedEOF && err != io.EOF {
		row.BodyOmittedReason = "body_read_failed"
		return row
	}
	row.Body = strings.ToValidUTF8(string(buf[:n]), "\uFFFD")
	return row
}
