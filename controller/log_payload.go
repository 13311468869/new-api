package controller

import (
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// maxRequestPayloadsPerQuery 限制单次返回条数，报文可能较大，避免一次拉满上行/下行带宽。
const maxRequestPayloadsPerQuery = 5

// GetLogRequestPayload 按 request_id 返回对应的客户请求报文，用于日志详情联动。
// 报文只保留最近 24 小时；仅管理员可查询，普通用户一律拒绝。
func GetLogRequestPayload(c *gin.Context) {
	if c.GetInt("role") < common.RoleAdminUser {
		common.ApiErrorMsg(c, "仅管理员可查看请求报文")
		return
	}
	requestId := strings.TrimSpace(c.Query("request_id"))
	if requestId == "" {
		common.ApiErrorMsg(c, "request_id is required")
		return
	}
	rows, err := model.GetRelayRequestPayloadsByRequestId(requestId)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if len(rows) > maxRequestPayloadsPerQuery {
		rows = rows[:maxRequestPayloadsPerQuery]
	}

	if rows == nil {
		rows = []model.RelayRequestPayload{}
	}
	common.ApiSuccess(c, gin.H{
		"request_id": requestId,
		"items":      rows,
		"retention":  "24h",
	})
}
