package service

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"

	"github.com/gin-gonic/gin"
)

func CloseResponseBodyGracefully(httpResponse *http.Response) {
	if httpResponse == nil || httpResponse.Body == nil {
		return
	}
	err := httpResponse.Body.Close()
	if err != nil {
		common.SysError(common.LogText("failed to close response body: %s", err.Error()))
	}
}

// hopByHopHeaders 是逐跳头与由本机/net-http 托管的头，不能从上游原样转发给客户端。
// 另见 RFC 7230 §6.1；Content-Encoding 不转发是因为本机并未对响应体重新编码。
var hopByHopHeaders = map[string]struct{}{
	"connection":          {},
	"keep-alive":          {},
	"proxy-authenticate":  {},
	"proxy-authorization": {},
	"te":                  {},
	"trailer":             {},
	"transfer-encoding":   {},
	"upgrade":             {},
	"content-encoding":    {},
	"content-length":      {},
}

// ShouldCopyUpstreamHeader checks whether a given upstream response header
// should be copied to the client response. It returns false for hop-by-hop
// headers, Content-Length / Content-Encoding (managed separately) and
// X-Oneapi-Request-Id (to preserve the local instance ID). When the upstream
// header is X-Oneapi-Request-Id, the value is captured into the Gin context
// for later logging.
func ShouldCopyUpstreamHeader(c *gin.Context, k string, v []string) bool {
	if strings.EqualFold(k, common.RequestIdKey) {
		if c != nil && len(v) > 0 {
			c.Set(common.UpstreamRequestIdKey, v[0])
		}
		return false
	}
	if _, blocked := hopByHopHeaders[strings.ToLower(k)]; blocked {
		return false
	}
	return true
}

// CopyUpstreamHeadersToClient 把上游响应头按统一规则写入客户端响应。
// 该操作是幂等的（同名头整体覆盖），可安全地在上游响应到达后、以及真正写 body 前各调用一次。
func CopyUpstreamHeadersToClient(c *gin.Context, header http.Header) {
	if c == nil || c.Writer == nil || header == nil {
		return
	}
	for k, v := range header {
		if !ShouldCopyUpstreamHeader(c, k, v) {
			continue
		}
		// 直接整体赋值，保留多值头（如 Set-Cookie），并让上游值覆盖本机默认值。
		c.Writer.Header()[k] = v
	}
}

func IOCopyBytesGracefully(c *gin.Context, src *http.Response, data []byte) {
	if c.Writer == nil {
		return
	}

	body := io.NopCloser(bytes.NewBuffer(data))

	// We shouldn't set the header before we parse the response body, because the parse part may fail.
	// And then we will have to send an error response, but in this case, the header has already been set.
	// So the httpClient will be confused by the response.
	// For example, Postman will report error, and we cannot check the response at all.
	if src != nil {
		CopyUpstreamHeadersToClient(c, src.Header)
	}

	// set Content-Length header manually BEFORE calling WriteHeader
	c.Writer.Header().Set("Content-Length", fmt.Sprintf("%d", len(data)))

	// Write header with status code (this sends the headers)
	if src != nil {
		c.Writer.WriteHeader(src.StatusCode)
	} else {
		c.Writer.WriteHeader(http.StatusOK)
	}

	_, err := io.Copy(c.Writer, body)
	if err != nil {
		logger.LogError(c, common.LogText("failed to copy response body: %s", err.Error()))
	}
	c.Writer.Flush()
}
