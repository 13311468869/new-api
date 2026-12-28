package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func openAPIUsageModelTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&User{}, &UserAccessToken{}, &Token{}, &Log{}))
	previousRedis := common.RedisEnabled
	previousDB, previousLogDB, previousOpenAPIUsageDB := DB, LOG_DB, OpenAPIUsageDB
	common.RedisEnabled = false
	t.Cleanup(func() {
		common.RedisEnabled = previousRedis
		DB, LOG_DB, OpenAPIUsageDB = previousDB, previousLogDB, previousOpenAPIUsageDB
	})
	DB = db
	LOG_DB = db
	OpenAPIUsageDB = db
	return db
}
