package trixorm

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type regressionCacheEntity struct {
	ORM  `orm:"redisCache"`
	ID   uint
	Name string
}

type regressionAuditEntity struct {
	ORM      `orm:"log;unique=TenantName:TenantID,Name"`
	ID       uint
	TenantID uint
	Name     string
}

func TestLoadByIDsCachedMissingAndRepeatedIDs(t *testing.T) {
	engine, cleanup := prepareTables(t, &Registry{}, 8, "negative_cache", "2.0", &regressionCacheEntity{})
	defer cleanup()
	entity := &regressionCacheEntity{Name: "present"}
	engine.Flush(entity)
	require.True(t, engine.LoadByID(uint64(entity.ID), &regressionCacheEntity{}))
	require.False(t, engine.LoadByID(999, &regressionCacheEntity{}))
	logger := &testLogHandler{}
	engine.RegisterQueryLogger(logger, true, false, false)
	var rows []*regressionCacheEntity
	assert.False(t, engine.LoadByIDs([]uint64{uint64(entity.ID), 999, uint64(entity.ID), 999}, &rows))
	require.Len(t, rows, 4)
	require.NotNil(t, rows[0])
	assert.Equal(t, "present", rows[0].Name)
	assert.Nil(t, rows[1])
	assert.Nil(t, rows[3])
	assert.Same(t, rows[0], rows[2])
	assert.Empty(t, logger.Logs, "cached missing IDs must not trigger another SQL query")
}

func TestORMRejectsInvalidTimeAssignments(t *testing.T) {
	engine, cleanup := prepareTables(t, &Registry{}, 8, "invalid_time", "2.0", &extraSetFieldEntity{}, &extraSetFieldRef{})
	defer cleanup()
	value := time.Date(2026, time.December, 24, 12, 0, 0, 0, time.Local)
	entity := &extraSetFieldEntity{}
	engine.Load(entity)
	entity.StartedAt = value
	entity.StartedAtPtr = &value
	for _, test := range []struct {
		field string
		value interface{}
	}{
		{"StartedAtPtr", "not a date"}, {"StartedAt", 42}, {"StartedAtPtr", 42},
	} {
		assert.Error(t, entity.SetField(test.field, test.value))
		assert.Equal(t, value, entity.StartedAt)
		assert.Equal(t, &value, entity.StartedAtPtr)
	}
}

func TestORMRejectsCacheFromWrongSchema(t *testing.T) {
	engine, cleanup := prepareTables(t, &Registry{}, 8, "wrong_cache_hash", "2.0", &regressionCacheEntity{})
	defer cleanup()
	entity := &regressionCacheEntity{Name: "present"}
	engine.Flush(entity)
	schema := engine.GetRegistry().GetTableSchemaForEntity(entity).(*tableSchema)
	encoded := newSerializer(nil)
	encoded.SerializeUInteger(schema.structureHash + 1)
	engine.GetRedis().Set(schema.getCacheKey(uint64(entity.ID)), encoded.Read(), 0)
	assert.PanicsWithError(t, schema.t.String()+" entity cache data use wrong hash", func() { engine.LoadByID(uint64(entity.ID), &regressionCacheEntity{}) })
}

func TestTableSchemaAuditDefaultsAndMetadata(t *testing.T) {
	engine, cleanup := prepareTables(t, &Registry{}, 8, "audit_defaults", "2.0", &regressionAuditEntity{}, &dbEntity{})
	defer cleanup()
	schema := engine.GetRegistry().GetTableSchemaForEntity(&regressionAuditEntity{}).(*tableSchema)
	assert.Equal(t, []string{"TenantID", "Name"}, schema.GetUniqueIndexes()["TenantName"])
	db := engine.GetMysql(schema.logPoolName)
	db.Exec("TRUNCATE TABLE `" + schema.logTableName + "`")
	db.Exec("INSERT INTO `"+schema.logTableName+"` (entity_id,added_at,meta,`before`,changes) VALUES (?,?,?,?,?)", 42, "2026-12-24 12:00:00", `{"actor":"Ada"}`, `{"Name":"before"}`, `{"Name":"after"}`)
	logs := schema.GetEntityLogs(engine, 42, nil, nil)
	require.Len(t, logs, 1)
	assert.Equal(t, "Ada", logs[0].Meta["actor"])
	assert.Equal(t, "before", logs[0].Before["Name"])
	assert.Equal(t, "after", logs[0].Changes["Name"])
	assert.Equal(t, "2026-12-24 12:00:00", logs[0].Date.Format(timeFormat))
	assert.Empty(t, engine.GetRegistry().GetTableSchemaForEntity(&dbEntity{}).GetEntityLogs(engine, 42, nil, nil))
}

type regressionMissingSearchPoolEntity struct {
	ORM
	ID   uint
	Name string `orm:"searchable=text"`
}

func TestTableSchemaRequiresRedisSearchPool(t *testing.T) {
	registry := &Registry{}
	registry.RegisterMySQLPool("root:root@tcp(localhost:3312)/test")
	registry.RegisterRedis("localhost:6382", "missing_search_pool", 15)
	registry.RegisterEntity(&regressionMissingSearchPoolEntity{})
	_, cleanup, err := registry.Validate()
	if cleanup != nil {
		defer cleanup()
	}
	require.EqualError(t, err, "missing redis search pool tag in trixorm.regressionMissingSearchPoolEntity")
}
