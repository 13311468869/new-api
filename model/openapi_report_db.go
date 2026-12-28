package model

import (
	"os"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/glebarez/sqlite"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// OpenAPIUsageDB is an optional, deliberately tiny read pool used only by the
// external usage-log API. It prevents a slow external report from occupying the
// connections that serve inference traffic.
var OpenAPIUsageDB *gorm.DB

// InitOpenAPIUsageDB opens a separate read pool on the same database. When no
// SQL DSN is configured (for example SQLite), callers fall back to LOG_DB.
func InitOpenAPIUsageDB() error {
	dsn := strings.TrimSpace(os.Getenv("OPENAPI_USAGE_SQL_DSN"))
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("LOG_SQL_DSN"))
	}
	if dsn == "" {
		dsn = strings.TrimSpace(os.Getenv("SQL_DSN"))
	}
	if dsn == "" {
		OpenAPIUsageDB = LOG_DB
		return nil
	}

	var dialector gorm.Dialector
	switch common.LogDatabaseType() {
	case common.DatabaseTypeMySQL:
		dialector = mysql.Open(dsn)
	case common.DatabaseTypePostgreSQL:
		dialector = postgres.Open(dsn)
	case common.DatabaseTypeSQLite:
		dialector = sqlite.Open(dsn)
	default:
		OpenAPIUsageDB = LOG_DB
		return nil
	}

	db, err := gorm.Open(dialector, &gorm.Config{})
	if err != nil {
		return err
	}
	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	maxOpen := common.GetEnvOrDefault("OPENAPI_USAGE_DB_MAX_OPEN_CONNS", 2)
	if maxOpen < 1 {
		maxOpen = 1
	}
	maxIdle := common.GetEnvOrDefault("OPENAPI_USAGE_DB_MAX_IDLE_CONNS", 2)
	if maxIdle > maxOpen {
		maxIdle = maxOpen
	}
	sqlDB.SetMaxOpenConns(maxOpen)
	sqlDB.SetMaxIdleConns(maxIdle)
	sqlDB.SetConnMaxLifetime(30 * time.Second)
	OpenAPIUsageDB = db
	return nil
}

// OpenAPIUsageStore returns the isolated read pool, falling back to the normal
// log store when a separate DSN is not available.
func OpenAPIUsageStore() *gorm.DB {
	if OpenAPIUsageDB != nil {
		return OpenAPIUsageDB
	}
	if LOG_DB != nil {
		return LOG_DB
	}
	return DB
}
