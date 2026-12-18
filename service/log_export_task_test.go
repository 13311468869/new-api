package service

import (
	"encoding/csv"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/model"
)

func TestLogExportRowColumnCount(t *testing.T) {
	log := &model.Log{
		CreatedAt: 1797500000,
		Type:      model.LogTypeConsume,
		Username:  "alice",
		TokenName: "tk",
		Group:     "default",
		ModelName: "qwen4-max",
		ChannelId: 98,
		IsStream:  true,
		Quota:     500000,
		Ip:        "1.2.3.4",
		RequestId: "req-1",
		Other:     `{"cache_tokens":12}`,
	}
	row := logExportRow(log)
	if len(row) != len(logExportHeader) {
		t.Fatalf("row has %d columns, header has %d", len(row), len(logExportHeader))
	}
}

func TestLogExportRowValues(t *testing.T) {
	log := &model.Log{
		CreatedAt:        1797500000,
		Type:             model.LogTypeConsume,
		Username:         "alice",
		ModelName:        "qwen4-max",
		ChannelId:        98,
		ChannelName:      "OpenAI-北京",
		Quota:            500000,
		PromptTokens:     10,
		CompletionTokens: 20,
		UseTime:          3,
	}
	row := logExportRow(log)
	if row[1] != "消费" {
		t.Errorf("type label = %q, want 消费", row[1])
	}
	if row[2] != "alice" {
		t.Errorf("username = %q", row[2])
	}
	if row[5] != "qwen4-max" {
		t.Errorf("model = %q", row[5])
	}
	if row[6] != "#98 OpenAI-北京" {
		t.Errorf("channel = %q", row[6])
	}
	if row[8] != "10" || row[9] != "20" {
		t.Errorf("tokens = %q/%q", row[8], row[9])
	}
	// 500000 quota 在 QuotaPerUnit=500000 下正好是 1 美元。
	if row[10] != "1.000000" {
		t.Errorf("quota = %q, want 1.000000", row[10])
	}
	if row[11] != "3" {
		t.Errorf("use_time = %q", row[11])
	}
	if !strings.HasPrefix(row[0], "2026-") && !strings.HasPrefix(row[0], "2027-") {
		t.Errorf("time = %q", row[0])
	}
}

func TestLogExportTypeLabels(t *testing.T) {
	cases := map[int]string{
		model.LogTypeTopup:   "充值",
		model.LogTypeManage:  "管理",
		model.LogTypeSystem:  "系统",
		model.LogTypeError:   "错误",
		model.LogTypeRefund:  "退款",
		model.LogTypeLogin:   "登录",
		model.LogTypeUnknown: "未知",
		99:                   "未知",
	}
	for in, want := range cases {
		if got := logExportTypeLabel(in); got != want {
			t.Errorf("label(%d) = %q, want %q", in, got, want)
		}
	}
}

// 详情字段里可能含逗号、引号和换行，必须由 csv 编码器转义，不能被拆列。
func TestLogExportCSVEscapesDetails(t *testing.T) {
	log := &model.Log{
		CreatedAt: 1797500000,
		Type:      model.LogTypeConsume,
		Other:     "{\"admin_info\":\"a,b\\nc\"}",
	}
	var buf strings.Builder
	w := csv.NewWriter(&buf)
	if err := w.Write(logExportRow(log)); err != nil {
		t.Fatal(err)
	}
	w.Flush()
	reader := csv.NewReader(strings.NewReader(buf.String()))
	records, err := reader.ReadAll()
	if err != nil {
		t.Fatalf("re-read failed: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("got %d records, want 1", len(records))
	}
	if len(records[0]) != len(logExportHeader) {
		t.Fatalf("got %d fields, want %d", len(records[0]), len(logExportHeader))
	}
	if records[0][len(records[0])-1] != log.Other {
		t.Errorf("details round-trip changed: %q", records[0][len(records[0])-1])
	}
}

func TestLogExportFilePathUsesTaskID(t *testing.T) {
	t.Setenv("LOG_EXPORT_DIR", t.TempDir())
	path := LogExportFilePath("systask_abc")
	if filepath.Base(path) != "systask_abc.csv" {
		t.Fatalf("path = %s", path)
	}
}

func TestPruneLogExportFiles(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old.csv")
	keep := filepath.Join(dir, "keep.csv")
	for _, p := range []string{old, keep} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	pruneLogExportFiles(dir)
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Errorf("old file should be pruned")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("fresh file should be kept: %v", err)
	}
}
