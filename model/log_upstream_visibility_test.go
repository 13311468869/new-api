package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// 上游请求 ID 是运维诊断信息：管理员/root 能看，普通用户连字段都不下发。
func TestFormatUserLogsUpstreamRequestIdVisibilityByRole(t *testing.T) {
	newLogs := func() []*Log {
		return []*Log{{
			UpstreamRequestId: "202611280817526303125968268d9d6nNr5C8wT",
			Other:             common.MapToJsonStr(map[string]any{"model_price": 0.01}),
		}}
	}

	t.Run("common user", func(t *testing.T) {
		logs := newLogs()
		formatUserLogsForRole(logs, 0, common.RoleCommonUser)
		assert.Empty(t, logs[0].UpstreamRequestId, "普通用户不应拿到上游请求 ID")
	})

	t.Run("admin", func(t *testing.T) {
		logs := newLogs()
		formatUserLogsForRole(logs, 0, common.RoleAdminUser)
		assert.Equal(t, "202611280817526303125968268d9d6nNr5C8wT", logs[0].UpstreamRequestId, "管理员应保留上游请求 ID")
	})

	t.Run("root", func(t *testing.T) {
		logs := newLogs()
		formatUserLogsForRole(logs, 0, common.RoleRootUser)
		assert.Equal(t, "202611280817526303125968268d9d6nNr5C8wT", logs[0].UpstreamRequestId, "root 应保留上游请求 ID")
	})

	t.Run("legacy formatter stays user scoped", func(t *testing.T) {
		logs := newLogs()
		formatUserLogs(logs, 0)
		assert.Empty(t, logs[0].UpstreamRequestId, "默认用户视角必须清空")
		parsed, err := common.StrToMap(logs[0].Other)
		require.NoError(t, err)
		assert.Equal(t, 0.01, parsed["model_price"])
	})
}
