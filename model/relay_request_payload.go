package model

import "github.com/QuantumNous/new-api/common"

// RelayRequestPayload 保存客户请求的原始报文，只用于排障，保留窗口由清理任务控制（默认 24 小时）。
// 通过 RequestId 与 logs 表的 request_id 一一对应，不复制日志里的计费字段。
type RelayRequestPayload struct {
	Id                int64  `json:"id" gorm:"primaryKey"`
	RequestId         string `json:"request_id" gorm:"type:varchar(64);index:idx_relay_payload_request_id;default:''"`
	UserId            int    `json:"user_id" gorm:"index:idx_relay_payload_user_time,priority:1"`
	TokenId           int    `json:"token_id"`
	ChannelId         int    `json:"channel_id"`
	ModelName         string `json:"model_name" gorm:"type:varchar(191);index"`
	RequestPath       string `json:"request_path" gorm:"type:varchar(255)"`
	Method            string `json:"method" gorm:"type:varchar(16)"`
	ContentType       string `json:"content_type" gorm:"type:varchar(128)"`
	IsStream          bool   `json:"is_stream"`
	BodyBytes         int64  `json:"body_bytes"`
	Truncated         bool   `json:"truncated"`
	BodyOmittedReason string `json:"body_omitted_reason" gorm:"type:varchar(32)"`
	Body              string `json:"body" gorm:"type:longtext"`
	CreatedAt         int64  `json:"created_at" gorm:"bigint;index:idx_relay_payload_created_at;index:idx_relay_payload_user_time,priority:2"`
}

func (RelayRequestPayload) TableName() string {
	return "relay_request_payloads"
}

// CreateRelayRequestPayload 写入一条请求报文记录。
func CreateRelayRequestPayload(row *RelayRequestPayload) error {
	if row == nil {
		return nil
	}
	ensureRelayRequestPayloadFields(row)
	return DB.Create(row).Error
}

func ensureRelayRequestPayloadFields(row *RelayRequestPayload) {
	if row.CreatedAt == 0 {
		row.CreatedAt = common.GetTimestamp()
	}
	// 表字段长度上限保护，避免超长值被数据库拒绝或被截断到非法编码。
	if len(row.RequestId) > 64 {
		row.RequestId = row.RequestId[:64]
	}
	if len(row.ModelName) > 191 {
		row.ModelName = row.ModelName[:191]
	}
	if len(row.RequestPath) > 255 {
		row.RequestPath = row.RequestPath[:255]
	}
	if len(row.ContentType) > 128 {
		row.ContentType = row.ContentType[:128]
	}
	if len(row.Method) > 16 {
		row.Method = row.Method[:16]
	}
}

// DeleteExpiredRelayRequestPayloads 分批删除 cutoff 之前（不含）的记录，返回删除行数。
// 分批是为了避免大表一次性 DELETE 长时间锁表；GET 与 DELETE 交替，对线上影响更小。
func DeleteExpiredRelayRequestPayloads(cutoff int64, batch int) (int64, error) {
	if batch <= 0 {
		batch = 1000
	}
	var total int64
	for {
		var ids []int64
		err := DB.Model(&RelayRequestPayload{}).
			Where("created_at < ?", cutoff).
			Order("id").
			Limit(batch).
			Pluck("id", &ids).Error
		if err != nil {
			return total, err
		}
		if len(ids) == 0 {
			return total, nil
		}
		res := DB.Where("id IN ?", ids).Delete(&RelayRequestPayload{})
		if res.Error != nil {
			return total, res.Error
		}
		total += res.RowsAffected
		if len(ids) < batch {
			return total, nil
		}
	}
}

// GetRelayRequestPayloadsByRequestId 按请求 id 查询报文，供日志详情联动。
func GetRelayRequestPayloadsByRequestId(requestId string) ([]RelayRequestPayload, error) {
	if requestId == "" {
		return nil, nil
	}
	var rows []RelayRequestPayload
	err := DB.Where("request_id = ?", requestId).Order("id").Find(&rows).Error
	return rows, err
}
