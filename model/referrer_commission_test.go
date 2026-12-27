package model

import (
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func setupReferrerCommissionDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "referrer.db")), &gorm.Config{})
	require.NoError(t, err)
	previous := DB
	DB = db
	t.Cleanup(func() {
		DB = previous
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	require.NoError(t, db.AutoMigrate(&User{}, &ReferrerCommissionConfig{}))
	return db
}

func TestListReferrerCommissionSummariesDefaultsAndConfig(t *testing.T) {
	db := setupReferrerCommissionDB(t)
	require.NoError(t, db.Create(&[]User{
		{Id: 1, Username: "boss", DisplayName: "老板", AffCode: "A001"},
		{Id: 2, Username: "other", DisplayName: "另一个", AffCode: "A002"},
		{Id: 10, Username: "custA", InviterId: 1, AffCode: "A010"},
		{Id: 11, Username: "custB", InviterId: 1, AffCode: "A011"},
		{Id: 12, Username: "custC", InviterId: 2, AffCode: "A012"},
	}).Error)
	require.NoError(t, db.Create(&ReferrerCommissionConfig{
		ReferrerId: 1, TaxRate: 0.1, CommissionRate: 0.3, Remark: "special",
	}).Error)

	rows, total, err := ListReferrerCommissionSummaries("", 0, 20)
	require.NoError(t, err)
	require.EqualValues(t, 2, total)
	require.Len(t, rows, 2)

	// 按用户 ID 倒序：2 在前，1 在后。
	require.Equal(t, 2, rows[0].ReferrerId)
	require.False(t, rows[0].Configured)
	require.Equal(t, DefaultReferrerCommissionTaxRate, rows[0].TaxRate)
	require.Equal(t, DefaultReferrerCommissionRate, rows[0].CommissionRate)
	require.EqualValues(t, 1, rows[0].CustomerCount)

	require.Equal(t, 1, rows[1].ReferrerId)
	require.True(t, rows[1].Configured)
	require.Equal(t, 0.1, rows[1].TaxRate)
	require.Equal(t, 0.3, rows[1].CommissionRate)
	require.Equal(t, "special", rows[1].Remark)
	require.EqualValues(t, 2, rows[1].CustomerCount)
}

func TestListReferrerCommissionSummariesSearch(t *testing.T) {
	db := setupReferrerCommissionDB(t)
	require.NoError(t, db.Create(&[]User{
		{Id: 1, Username: "boss", DisplayName: "老板", AffCode: "A001"},
		{Id: 10, Username: "custA", InviterId: 1, AffCode: "A010"},
	}).Error)

	rows, total, err := ListReferrerCommissionSummaries("老板", 0, 20)
	require.NoError(t, err)
	require.EqualValues(t, 1, total)
	require.Len(t, rows, 1)
	require.Equal(t, 1, rows[0].ReferrerId)
}
