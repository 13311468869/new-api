package operation_setting

import (
	"strconv"
	"strings"
)

// PayloadCaptureEnabled 控制是否把客户请求报文落库。
// 默认关闭：报文按原始请求体保存（单条上限 1MiB，保留 24 小时），
// 大流量下开启会快速占用数据库，必须显式打开。
var PayloadCaptureEnabled = false

// PayloadCaptureChannels 是允许落库的渠道 ID 白名单，逗号分隔；为空表示全部渠道。
var PayloadCaptureChannels = ""

// NormalizePayloadCaptureChannels 归一化渠道白名单：只保留正整数，去重，按出现顺序用逗号拼接。
func NormalizePayloadCaptureChannels(raw string) string {
	ids := payloadCaptureChannelIds(raw)
	parts := make([]string, 0, len(ids))
	for _, id := range ids {
		parts = append(parts, strconv.Itoa(id))
	}
	return strings.Join(parts, ",")
}

// PayloadCaptureChannelSet 解析白名单；返回 nil 表示不限制渠道（全部渠道）。
func PayloadCaptureChannelSet() map[int]struct{} {
	ids := payloadCaptureChannelIds(PayloadCaptureChannels)
	if len(ids) == 0 {
		return nil
	}
	set := make(map[int]struct{}, len(ids))
	for _, id := range ids {
		set[id] = struct{}{}
	}
	return set
}

func payloadCaptureChannelIds(raw string) []int {
	fields := strings.FieldsFunc(raw, func(r rune) bool {
		switch r {
		case ',', '，', ';', '；', ' ', '\t', '\n', '\r':
			return true
		}
		return false
	})
	seen := make(map[int]struct{}, len(fields))
	ids := make([]int, 0, len(fields))
	for _, field := range fields {
		value, err := strconv.Atoi(strings.TrimSpace(field))
		if err != nil || value <= 0 {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		ids = append(ids, value)
	}
	return ids
}
