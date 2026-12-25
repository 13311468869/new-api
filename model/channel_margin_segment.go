package model

import (
	"fmt"
	"strings"
	"sync"
	"time"
)

// channel_margin_monthly 在部分部署里多了三列时间段：
//
//	segment_start / segment_end  该行覆盖的真实时间区间
//	price_window_start           该区间起点对应的「进价生效窗口」起点
//
// 这三列刻意不挂到 ChannelMarginMonthly 结构上：那个结构在 AutoMigrate 列表里，
// 一旦声明了字段，启动时就会按 Go 类型去改线上表（线上可能是 DATETIME，也可能是
// BIGINT，赌错就是把报表数据改坏）。所以这里运行时探一次列类型，读用字符串统一
// 接收（BIGINT 与 DATETIME 都能落到 string），写时按探测出的类型构造值。
const (
	marginSegmentTableName = "channel_margin_monthly"
	segmentTimeLayout      = "2006-01-02 15:04:05"
)

type segmentKind int

const (
	segmentKindMissing segmentKind = iota // 表里没有这三列
	segmentKindInt                        // BIGINT：unix 秒
	segmentKindTime                       // DATETIME / TIMESTAMP：时间字符串
)

type segmentColumnInfo struct {
	kind segmentKind
	typ  string
}

// 按 DB 句柄缓存：生产只有一个连接池，测试会在同一个进程里换库。
var (
	segmentColumnsMu    sync.Mutex
	segmentColumnsCache = map[string]segmentColumnInfo{}
)

func segmentColumns() segmentColumnInfo {
	key := "nil"
	if DB != nil {
		key = fmt.Sprintf("%p", DB)
	}
	segmentColumnsMu.Lock()
	if info, ok := segmentColumnsCache[key]; ok {
		segmentColumnsMu.Unlock()
		return info
	}
	info := detectSegmentColumns()
	segmentColumnsCache[key] = info
	segmentColumnsMu.Unlock()
	return info
}

func detectSegmentColumns() segmentColumnInfo {
	if DB == nil {
		return segmentColumnInfo{kind: segmentKindMissing}
	}
	// 用 GORM 的 Migrator 取列类型：sqlite / mysql 都支持，
	// 比自己拼 PRAGMA 或 information_schema 更稳。
	cols, err := DB.Migrator().ColumnTypes(marginSegmentTableName)
	if err != nil || len(cols) == 0 {
		return segmentColumnInfo{kind: segmentKindMissing}
	}
	for _, col := range cols {
		if !strings.EqualFold(col.Name(), "segment_start") {
			continue
		}
		return kindFromType(col.DatabaseTypeName())
	}
	return segmentColumnInfo{kind: segmentKindMissing}
}

func kindFromType(raw string) segmentColumnInfo {
	typ := strings.ToLower(strings.TrimSpace(raw))
	if strings.Contains(typ, "int") {
		return segmentColumnInfo{kind: segmentKindInt, typ: typ}
	}
	return segmentColumnInfo{kind: segmentKindTime, typ: typ}
}

// MonthSegment 是一行的时间段信息。原始值统一按字符串返回，
// 上层再格式化：BIGINT 会拿到 "1764547200"，DATETIME 会拿到 "2026-12-01 00:00:00"。
type MonthSegment struct {
	SegmentStart     string `json:"segment_start"`
	SegmentEnd       string `json:"segment_end"`
	PriceWindowStart string `json:"price_window_start"`
}

// GetChannelMarginMonthlySegments 按行 id 读出某个月的时间段。
// 表里没有这三列、或读取失败时返回 nil，调用方按「该月没有时间段」处理。
func GetChannelMarginMonthlySegments(month string) map[int64]MonthSegment {
	info := segmentColumns()
	if info.kind == segmentKindMissing || month == "" {
		return nil
	}
	var rows []struct {
		Id               int64
		SegmentStart     string
		SegmentEnd       string
		PriceWindowStart string
	}
	err := DB.Table(marginSegmentTableName).
		Select("id, segment_start, segment_end, price_window_start").
		Where("month = ?", month).
		Scan(&rows).Error
	if err != nil {
		return nil
	}
	segments := make(map[int64]MonthSegment, len(rows))
	for _, row := range rows {
		segments[row.Id] = MonthSegment{
			SegmentStart:     row.SegmentStart,
			SegmentEnd:       row.SegmentEnd,
			PriceWindowStart: row.PriceWindowStart,
		}
	}
	return segments
}

// SegmentWriteValues 把整月区间换算成三列该写的值；价格窗口起点默认等于区间起点。
// ok=false 表示表里没有时间段列，调用方照旧写、不带这三列。
func SegmentWriteValues(start, end int64) (kind segmentKind, startVal, endVal, windowVal any, ok bool) {
	return SegmentWriteValuesAt(start, end, start)
}

// SegmentWriteValuesAt 把跑批的一个真实时间区间换算成三列该写的值。
// windowStart 是这个区间对应的进价窗口起点；仅当区间起点就是窗口起点时两者相同。
func SegmentWriteValuesAt(start, end, windowStart int64) (kind segmentKind, startVal, endVal, windowVal any, ok bool) {
	info := segmentColumns()
	switch info.kind {
	case segmentKindInt:
		return info.kind, start, end, windowStart, true
	case segmentKindTime:
		return info.kind, formatSegmentTime(start), formatSegmentTime(end), formatSegmentTime(windowStart), true
	default:
		return segmentKindMissing, nil, nil, nil, false
	}
}

func formatSegmentTime(unix int64) string {
	return time.Unix(unix, 0).In(time.Local).Format(segmentTimeLayout)
}
