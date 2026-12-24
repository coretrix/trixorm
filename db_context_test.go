package trixorm

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDBQueriesWithTimeLimit(t *testing.T) {
	engine, cleanup := prepareTables(t, &Registry{}, 8, "db_context", "2.0", &dbEntity{})
	defer cleanup()
	engine.SetQueryTimeLimit(2)
	logger := &testLogHandler{}
	engine.RegisterQueryLogger(logger, true, false, false)
	db := engine.GetMysql()
	for _, transaction := range []bool{false, true} {
		name := "without transaction"
		if transaction {
			name = "with transaction"
		}
		t.Run(name, func(t *testing.T) {
			if transaction {
				db.Begin()
				defer db.Rollback()
			}
			result := db.Exec("INSERT INTO `dbEntity` (`Name`) VALUES (?)", name)
			id := result.LastInsertId()
			var loaded string
			require.True(t, db.QueryRow(NewWhere("SELECT `Name` FROM `dbEntity` WHERE ID = ?", id), &loaded))
			assert.Equal(t, name, loaded)
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			rows, err := db.client.QueryContext(ctx, "SELECT `Name` FROM `dbEntity` WHERE ID = ?", id)
			require.NoError(t, err)
			require.True(t, rows.Next())
			require.NoError(t, rows.Scan(&loaded))
			assert.Equal(t, name, loaded)
			assert.False(t, rows.Next())
			require.NoError(t, rows.Close())
		})
	}
	assert.NotEmpty(t, logger.Logs)
}

func TestSQLClientContextErrors(t *testing.T) {
	engine, cleanup := prepareTables(t, &Registry{}, 8, "client_context_errors", "2.0", &dbEntity{})
	defer cleanup()
	db := engine.GetMysql()
	for _, transaction := range []bool{false, true} {
		name := "without transaction"
		if transaction {
			name = "with transaction"
		}
		t.Run(name, func(t *testing.T) {
			if transaction {
				db.Begin()
				defer db.Rollback()
			}
			_, err := db.client.ExecContext(context.Background(), "INVALID QUERY")
			require.Error(t, err)
			_, err = db.client.QueryContext(context.Background(), "INVALID QUERY")
			require.Error(t, err)
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			_, err = db.client.ExecContext(ctx, "SELECT 1")
			assert.ErrorIs(t, err, context.Canceled)
			_, err = db.client.QueryContext(ctx, "SELECT 1")
			assert.ErrorIs(t, err, context.Canceled)
		})
	}
}
