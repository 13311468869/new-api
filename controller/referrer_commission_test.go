package controller

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/model"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupReferrerControllerDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "referrer-controller.db")), &gorm.Config{})
	require.NoError(t, err)
	previous := model.DB
	model.DB = db
	t.Cleanup(func() {
		model.DB = previous
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.ReferrerCommissionConfig{}))
	require.NoError(t, db.Create(&[]model.User{
		{Id: 1, Username: "boss", AffCode: "B001", DisplayName: "老板"},
		{Id: 10, Username: "custA", AffCode: "C010", InviterId: 1},
	}).Error)
	return db
}

func callReferrerHandler(t *testing.T, handler gin.HandlerFunc, method, target, body string) map[string]any {
	t.Helper()
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	request := httptest.NewRequest(method, target, nil)
	if body != "" {
		request = httptest.NewRequest(method, target, io.NopCloser(strings.NewReader(body)))
		request.Header.Set("Content-Type", "application/json")
	}
	context.Request = request
	handler(context)

	var payload map[string]any
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &payload))
	return payload
}

func TestAdminUpdateReferrerCommissionConfigValidation(t *testing.T) {
	setupReferrerControllerDB(t)

	invalid := callReferrerHandler(t, AdminUpdateReferrerCommissionConfig, http.MethodPut, "/api/affiliate/configs",
		`{"referrer_id":1,"tax_rate":1.2,"commission_rate":0.3}`)
	require.Equal(t, false, invalid["success"])
	require.Contains(t, invalid["message"], "税费点数")

	valid := callReferrerHandler(t, AdminUpdateReferrerCommissionConfig, http.MethodPut, "/api/affiliate/configs",
		`{"referrer_id":1,"tax_rate":0.1,"commission_rate":0.3,"remark":"special"}`)
	require.Equal(t, true, valid["success"])

	cfg, err := model.GetReferrerCommissionConfig(1)
	require.NoError(t, err)
	require.NotNil(t, cfg)
	require.Equal(t, 0.1, cfg.TaxRate)
	require.Equal(t, 0.3, cfg.CommissionRate)
	require.Equal(t, "special", cfg.Remark)
}

func TestAdminListReferrerCommissionConfigs(t *testing.T) {
	setupReferrerControllerDB(t)

	listed := callReferrerHandler(t, AdminListReferrerCommissionConfigs, http.MethodGet,
		"/api/affiliate/configs?page=1&page_size=20", "")
	require.Equal(t, true, listed["success"])
	data, ok := listed["data"].(map[string]any)
	require.True(t, ok)
	require.EqualValues(t, 1, data["total"])
	items, ok := data["items"].([]any)
	require.True(t, ok)
	require.Len(t, items, 1)
	row := items[0].(map[string]any)
	require.EqualValues(t, 1, row["referrer_id"])
	require.Equal(t, false, row["configured"])
	require.Equal(t, model.DefaultReferrerCommissionRate, row["commission_rate"])
}
