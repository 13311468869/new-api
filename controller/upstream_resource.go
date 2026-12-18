package controller

import (
	"errors"
	"strconv"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
)

// GetUpstreamResources 返回上游资源列表，附带每个上游下的渠道数量。
func GetUpstreamResources(c *gin.Context) {
	items, err := model.ListUpstreamResources()
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if items == nil {
		items = []*model.UpstreamResource{}
	}
	common.ApiSuccess(c, items)
}

// CreateUpstreamResource 新增一个上游资源。
func CreateUpstreamResource(c *gin.Context) {
	var req model.UpstreamResource
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	req.Id = 0
	if err := model.InsertUpstreamResource(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, req)
}

// UpdateUpstreamResource 修改上游资源基础信息。
func UpdateUpstreamResource(c *gin.Context) {
	var req model.UpstreamResource
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	if req.Id <= 0 {
		id, err := strconv.Atoi(c.Param("id"))
		if err != nil {
			common.ApiError(c, errors.New("invalid upstream id"))
			return
		}
		req.Id = id
	}
	if err := model.UpdateUpstreamResource(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, req)
}

// DeleteUpstreamResource 删除上游资源；仍有渠道绑定时拒绝。
func DeleteUpstreamResource(c *gin.Context) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, errors.New("invalid upstream id"))
		return
	}
	if err := model.DeleteUpstreamResource(id); err != nil {
		if errors.Is(err, model.ErrUpstreamResourceInUse) {
			common.ApiErrorMsg(c, "该上游资源下仍有渠道，请先把渠道改到别的上游或置空")
			return
		}
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}

// SetChannelUpstream 绑定/解绑渠道的上游资源。
// 请求体 {"upstream_id": 12} 或 {"upstream_id": null}。
func SetChannelUpstream(c *gin.Context) {
	channelId, err := strconv.Atoi(c.Param("id"))
	if err != nil {
		common.ApiError(c, errors.New("invalid channel id"))
		return
	}
	var req struct {
		UpstreamId *int `json:"upstream_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.SetChannelUpstream(channelId, req.UpstreamId); err != nil {
		common.ApiError(c, err)
		return
	}
	channel, err := model.GetChannelById(channelId, false)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, channel)
}
