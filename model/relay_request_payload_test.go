package model

import (
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRelayRequestPayloadCreateAndQueryByRequestId(t *testing.T) {
	truncateTables(t)

	row := &RelayRequestPayload{
		RequestId:   "req-payload-1",
		UserId:      7,
		TokenId:     11,
		ChannelId:   3,
		ModelName:   "gpt-4o",
		RequestPath: "/v1/chat/completions",
		Method:      "POST",
		ContentType: "application/json",
		IsStream:    true,
		BodyBytes:   42,
		Body:        `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}]}`,
	}
	require.NoError(t, CreateRelayRequestPayload(row))
	require.NotZero(t, row.Id)
	require.NotZero(t, row.CreatedAt, "创建时应自动填充时间戳")

	rows, err := GetRelayRequestPayloadsByRequestId("req-payload-1")
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, row.Body, rows[0].Body)
	assert.Equal(t, 7, rows[0].UserId)
	assert.True(t, rows[0].IsStream)

	other, err := GetRelayRequestPayloadsByRequestId("req-not-exist")
	require.NoError(t, err)
	assert.Empty(t, other)
}

func TestDeleteExpiredRelayRequestPayloadsKeepsRecentWindow(t *testing.T) {
	truncateTables(t)

	now := common.GetTimestamp()
	old := &RelayRequestPayload{RequestId: "req-old", UserId: 1, Body: "old", CreatedAt: now - 25*60*60}
	fresh := &RelayRequestPayload{RequestId: "req-fresh", UserId: 1, Body: "fresh", CreatedAt: now - 60}
	require.NoError(t, CreateRelayRequestPayload(old))
	require.NoError(t, CreateRelayRequestPayload(fresh))

	cutoff := now - int64((24 * time.Hour).Seconds())
	deleted, err := DeleteExpiredRelayRequestPayloads(cutoff, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 1, deleted, "应只删除 24 小时前的记录")

	rows, err := GetRelayRequestPayloadsByRequestId("req-fresh")
	require.NoError(t, err)
	assert.Len(t, rows, 1)
}

func TestRelayRequestPayloadTruncatesOversizedFields(t *testing.T) {
	truncateTables(t)

	// 超长字段应被截断到列长度，避免写入被数据库拒绝。
	oversized := ""
	for i := 0; i < 100; i++ {
		oversized += "0123456789"
	}
	row := &RelayRequestPayload{
		RequestId:   oversized,
		ModelName:   oversized,
		RequestPath: oversized,
		Method:      "POST",
	}
	require.NoError(t, CreateRelayRequestPayload(row))
	assert.LessOrEqual(t, len(row.RequestId), 64)
	assert.LessOrEqual(t, len(row.ModelName), 191)
	assert.LessOrEqual(t, len(row.RequestPath), 255)

	rows, err := GetRelayRequestPayloadsByRequestId(row.RequestId)
	require.NoError(t, err)
	assert.Len(t, rows, 1)
}
