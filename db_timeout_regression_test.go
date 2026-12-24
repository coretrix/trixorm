//go:build known_db_timeout_regressions

package trixorm

// These tests intentionally reproduce existing DB timeout bugs. Run separately:
// go test -tags known_db_timeout_regressions -run '^TestDB.*Regression$' .

import (
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDBQueryTimeLimitErrorClassificationRegression(t *testing.T) {
	engine, cleanup := prepareTables(t, &Registry{}, 8, "db_errors", "2.0", &dbEntity{})
	defer cleanup()
	engine.SetQueryTimeLimit(2)
	db := engine.GetMysql()
	t.Run("missing row returns false without a timeout", func(t *testing.T) {
		var name string
		assert.NotPanics(t, func() {
			assert.False(t, db.QueryRow(NewWhere("SELECT `Name` FROM `dbEntity` WHERE ID = ?", 999), &name))
		})
	})
	for _, test := range []struct {
		name  string
		query func()
	}{
		{"exec syntax error", func() { db.Exec("INVALID QUERY") }},
		{"query syntax error", func() { _, closeRows := db.Query("INVALID QUERY"); closeRows() }},
		{"query row syntax error", func() { var value string; db.QueryRow(NewWhere("INVALID QUERY"), &value) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			var panicValue interface{}
			func() { defer func() { panicValue = recover() }(); test.query() }()
			var sqlError *mysql.MySQLError
			require.IsType(t, sqlError, panicValue, "a SQL error must not be relabeled as timeout")
			assert.Equal(t, uint16(1064), panicValue.(*mysql.MySQLError).Number)
		})
	}
}

func TestDBQueryRowsContextLifetimeRegression(t *testing.T) {
	engine, cleanup := prepareTables(t, &Registry{}, 8, "db_rows_lifetime", "2.0", &dbEntity{})
	defer cleanup()
	engine.SetQueryTimeLimit(2)
	assert.NotPanics(t, func() {
		rows, closeRows := engine.GetMysql().Query("SELECT 42")
		defer closeRows()
		if !rows.Next() {
			t.Error("query context was canceled before reading rows")
			return
		}
		var value int
		rows.Scan(&value)
		assert.Equal(t, 42, value)
	})
}
