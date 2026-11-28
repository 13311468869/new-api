package common

import (
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// UpstreamRequestIdSourceKey 记录「上游请求 id 来自哪个响应头」，便于排查不同上游。
const UpstreamRequestIdSourceKey = "upstream_request_id_source"

// upstreamRequestIdHeaderCandidates 是各上游常见的请求 id 响应头，按优先级从高到低排列。
// 本系统自身与其它 new-api 中转优先，其次是各云厂商与通用追踪头。
var upstreamRequestIdHeaderCandidates = []string{
	"X-Oneapi-Request-Id",   // new-api 上游
	"X-Newapi-Request-Id",   // 同源的其它写法
	"X-Upstream-Request-Id", // 其它中转链路透传的上游 id
	"X-Request-Id",          // 通用
	"Request-Id",            // 通用
	"X-Amzn-Request-Id",     // AWS Bedrock
	"X-Amzn-Trace-Id",       // AWS 链路追踪
	"X-Goog-Request-Id",     // Google / Vertex
	"X-Aliyun-Request-Id",   // 阿里云
	"X-Tt-Logid",            // 火山引擎 / 豆包
	"X-Correlation-Id",      // 通用关联 id
	"X-Trace-Id",            // 通用追踪 id
	"Traceparent",           // W3C Trace Context
	"X-B3-TraceId",          // B3 / Zipkin
	"Cf-Ray",                // Cloudflare
}

// CaptureUpstreamRequestId 按优先级从上游响应头中提取请求 id，写入 gin context。
// 返回命中值；未命中时返回空字符串。命中后会把来源头名写入 UpstreamRequestIdSourceKey。
func CaptureUpstreamRequestId(c *gin.Context, header http.Header) string {
	if c == nil || header == nil {
		return ""
	}
	for _, name := range upstreamRequestIdHeaderCandidates {
		value := strings.TrimSpace(header.Get(name))
		if value == "" {
			continue
		}
		c.Set(UpstreamRequestIdKey, value)
		c.Set(UpstreamRequestIdSourceKey, name)
		return value
	}
	return ""
}

// UpstreamRequestIdFromHeader 只做提取，不写 context，供纯函数场景复用。
func UpstreamRequestIdFromHeader(header http.Header) (string, string) {
	if header == nil {
		return "", ""
	}
	for _, name := range upstreamRequestIdHeaderCandidates {
		value := strings.TrimSpace(header.Get(name))
		if value != "" {
			return value, name
		}
	}
	return "", ""
}
