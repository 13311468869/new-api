package service

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/operation_setting"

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
// 只记录真正进入转发流程的请求（调用点位于预扣与渠道选择之后）。
func RecordRequestPayload(c *gin.Context, relayInfo *relaycommon.RelayInfo) {
	// 可观测性功能绝不允许影响转发主链路：任何意外都吞掉，只记系统日志。
	defer func() {
		if r := recover(); r != nil {
			common.SysError(fmt.Sprintf("request payload recorder panicked: %v", r))
		}
	}()
	if c == nil || c.Request == nil || relayInfo == nil {
		return
	}
	if relayInfo.RelayFormat == types.RelayFormatOpenAIRealtime {
		// Realtime 走 WebSocket，没有 HTTP 请求体。
		return
	}
	channelId := channelIdOf(relayInfo)
	if !PayloadCaptureEnabledForChannel(channelId) {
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

// PayloadCaptureEnabledForChannel 判断这个渠道是否需要落库：
// 总开关打开，且渠道命中白名单；白名单为空表示全部渠道。
// 配置改动通过 option 热更新，下一次请求即生效，不需要重启实例。
func PayloadCaptureEnabledForChannel(channelId int) bool {
	if !operation_setting.PayloadCaptureEnabled {
		return false
	}
	channels := operation_setting.PayloadCaptureChannelSet()
	if len(channels) == 0 {
		// 未配置白名单：全部渠道。
		return true
	}
	if channelId <= 0 {
		// 拿不到渠道（例如渠道选择失败）时，白名单模式下不落库。
		return false
	}
	_, ok := channels[channelId]
	return ok
}

// channelIdOf 安全读取渠道 id：ChannelMeta 尚未初始化（nil）时返回 0，避免解引用 panic。
func channelIdOf(relayInfo *relaycommon.RelayInfo) int {
	if relayInfo == nil || relayInfo.ChannelMeta == nil {
		return 0
	}
	return relayInfo.ChannelMeta.ChannelId
}

func buildRequestPayloadRow(c *gin.Context, relayInfo *relaycommon.RelayInfo) *model.RelayRequestPayload {
	row := &model.RelayRequestPayload{
		RequestId:   c.GetString(common.RequestIdKey),
		UserId:      relayInfo.UserId,
		TokenId:     relayInfo.TokenId,
		ChannelId:   channelIdOf(relayInfo),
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
