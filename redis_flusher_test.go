package trixorm

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedisFlusher(t *testing.T) {
	registry := &Registry{}
	registry.RegisterRedis("localhost:6382", "", 15)
	registry.RegisterRedis("localhost:6382", "", 15, "second")
	registry.RegisterRedisStream("test-stream", "default", []string{"test-group"})
	registry.RegisterRedisStream("test-stream-2", "default", []string{"test-group-2"})
	validatedRegistry, def, err := registry.Validate()
	assert.NoError(t, err)
	defer def()
	engine := validatedRegistry.CreateEngine()
	r := engine.GetRedis()
	r.FlushDB()

	testLogger := &testLogHandler{}
	engine.RegisterQueryLogger(testLogger, false, true, false)

	flusher := &redisFlusher{engine: engine}

	flusher.Del("default")
	flusher.Del("default", "del_key")
	flusher.Del("default", "del_key_2")
	flusher.Flush()
	assert.Len(t, testLogger.Logs, 1)
	assert.Equal(t, "default", testLogger.Logs[0]["pool"])
	assert.Equal(t, "DEL", testLogger.Logs[0]["operation"])
	assert.Equal(t, "DEL del_key del_key_2", testLogger.Logs[0]["query"])

	testLogger.clear()
	flusher.Publish("test-stream", "my_body")
	flusher.Flush()
	assert.Len(t, testLogger.Logs, 1)
	assert.Equal(t, "default", testLogger.Logs[0]["pool"])
	assert.Equal(t, "XADD", testLogger.Logs[0]["operation"])

	testLogger.clear()
	flusher.Publish("test-stream", "my_body")
	flusher.Publish("test-stream", "my_body_2")
	flusher.Flush()
	assert.Len(t, testLogger.Logs, 1)
	assert.Equal(t, "default", testLogger.Logs[0]["pool"])
	assert.Equal(t, "PIPELINE EXEC", testLogger.Logs[0]["operation"])

	testLogger.clear()
	flusher.HSet("default", "my_key", "a", "b", "c", "d")
	flusher.Flush()
	assert.Len(t, testLogger.Logs, 1)
	assert.Equal(t, "default", testLogger.Logs[0]["pool"])
	assert.Equal(t, "HSET", testLogger.Logs[0]["operation"])
	assert.Equal(t, "HSET my_key  a b c d", testLogger.Logs[0]["query"])

	testLogger.clear()
	flusher.Del("default", "del_key")
	flusher.Del("default", "del_key_2")
	flusher.Publish("test-stream", "my_body")
	flusher.Publish("test-stream-2", "my_body")
	flusher.HSet("default", "my_key", "a", "b")
	flusher.HSet("default", "my_key", "c", "d")
	flusher.Flush()
	assert.Len(t, testLogger.Logs, 1)
	assert.Equal(t, "default", testLogger.Logs[0]["pool"])
	assert.Equal(t, "PIPELINE EXEC", testLogger.Logs[0]["operation"])

	testLogger.clear()
	flusher.Del("default", "my_key")
	flusher.Del("second", "my_key_2")
	flusher.Flush()
	assert.Len(t, testLogger.Logs, 2)
	if testLogger.Logs[0]["pool"] == "default" {
		assert.Equal(t, "default", testLogger.Logs[0]["pool"])
		assert.Equal(t, "DEL", testLogger.Logs[0]["operation"])
		assert.Equal(t, "DEL my_key", testLogger.Logs[0]["query"])
		assert.Equal(t, "second", testLogger.Logs[1]["pool"])
		assert.Equal(t, "DEL", testLogger.Logs[1]["operation"])
		assert.Equal(t, "DEL my_key_2", testLogger.Logs[1]["query"])
	} else {
		assert.Equal(t, "default", testLogger.Logs[1]["pool"])
		assert.Equal(t, "DEL", testLogger.Logs[1]["operation"])
		assert.Equal(t, "DEL my_key", testLogger.Logs[1]["query"])
		assert.Equal(t, "second", testLogger.Logs[0]["pool"])
		assert.Equal(t, "DEL", testLogger.Logs[0]["operation"])
		assert.Equal(t, "DEL my_key_2", testLogger.Logs[0]["query"])
	}
}

func TestRedisFlusherWriteScenarios(t *testing.T) {
	registry := &Registry{}
	registry.RegisterRedis("localhost:6382", "flusher-default", 15)
	registry.RegisterRedis("localhost:6382", "flusher-second", 14, "second")
	registry.RegisterRedisStream("flusher-events", "default", []string{"test-group"})
	registry.RegisterRedisStream("flusher-events-other", "default", []string{"test-group"})
	registry.RegisterRedisStream("flusher-events-second", "second", []string{"test-group"})
	validated, cleanup, err := registry.Validate()
	require.NoError(t, err)
	t.Cleanup(cleanup)
	engine := validated.CreateEngine()

	t.Run("single key set keeps the last value without a pipeline", func(t *testing.T) {
		cache := engine.GetRedis()
		cache.FlushDB()
		logger := &testLogHandler{}
		engine.RegisterQueryLogger(logger, false, true, false)
		flusher := &redisFlusher{engine: engine}
		flusher.Set("default", "value", "first")
		flusher.Set("default", "value", "last")
		flusher.Flush()
		require.Len(t, logger.Logs, 1)
		assert.Equal(t, "SET", logger.Logs[0]["operation"])
		value, found := cache.Get("value")
		require.True(t, found)
		assert.Equal(t, "last", value)
		logger.clear()
		flusher.Flush()
		assert.Empty(t, logger.Logs, "a completed flush must not replay commands")
	})

	t.Run("sets join queued hash commands and flush together", func(t *testing.T) {
		cache := engine.GetRedis()
		cache.FlushDB()
		logger := &testLogHandler{}
		engine.RegisterQueryLogger(logger, false, true, false)
		flusher := &redisFlusher{engine: engine}
		flusher.HSet("default", "hash", "name", "Ada")
		flusher.Set("default", "first", "one")
		flusher.Set("default", "second", "two")
		flusher.Flush()
		require.Len(t, logger.Logs, 1)
		assert.Equal(t, "PIPELINE EXEC", logger.Logs[0]["operation"])
		assert.Equal(t, map[string]string{"name": "Ada"}, cache.HGetAll("hash"))
		assert.Equal(t, []interface{}{"one", "two"}, cache.MGet("first", "second"))
	})

	t.Run("single operations in separate pools execute directly", func(t *testing.T) {
		first, second := engine.GetRedis(), engine.GetRedis("second")
		first.FlushDB()
		second.FlushDB()
		logger := &testLogHandler{}
		engine.RegisterQueryLogger(logger, false, true, false)
		flusher := &redisFlusher{engine: engine}
		flusher.HSet("default", "shared-key", "name", "Ada")
		flusher.Set("second", "shared-key", "separate value")
		flusher.Flush()
		require.Len(t, logger.Logs, 2)
		operations := map[string]interface{}{}
		for _, entry := range logger.Logs {
			operations[entry["pool"].(string)] = entry["operation"]
		}
		assert.Equal(t, map[string]interface{}{"default": "HSET", "second": "SET"}, operations)
		assert.Equal(t, map[string]string{"name": "Ada"}, first.HGetAll("shared-key"))
		value, found := second.Get("shared-key")
		require.True(t, found)
		assert.Equal(t, "separate value", value)
	})

	t.Run("multiple pools pipeline writes and publish all stream events", func(t *testing.T) {
		first, second := engine.GetRedis(), engine.GetRedis("second")
		first.FlushDB()
		second.FlushDB()
		flusher := &redisFlusher{engine: engine}
		for _, pool := range []string{"default", "second"} {
			cache := engine.GetRedis(pool)
			cache.Set("old", "remove me", 0)
			flusher.Del(pool, "old")
			flusher.HSet(pool, "hash", "name", pool)
			flusher.Set(pool, "value", pool)
		}
		flusher.Publish("flusher-events", "first")
		flusher.Publish("flusher-events", "second")
		flusher.Publish("flusher-events-other", "other")
		flusher.Publish("flusher-events-second", "separate")
		flusher.Flush()
		for _, pool := range []string{"default", "second"} {
			cache := engine.GetRedis(pool)
			assert.Zero(t, cache.Exists("old"))
			assert.Equal(t, map[string]string{"name": pool}, cache.HGetAll("hash"))
			value, found := cache.Get("value")
			require.True(t, found)
			assert.Equal(t, pool, value)
		}
		for _, stream := range []struct {
			name   string
			pool   string
			bodies []string
		}{
			{"flusher-events", "default", []string{"first", "second"}},
			{"flusher-events-other", "default", []string{"other"}},
			{"flusher-events-second", "second", []string{"separate"}},
		} {
			messages := engine.GetRedis(stream.pool).XRange(stream.name, "-", "+", 10)
			require.Len(t, messages, len(stream.bodies))
			for index, message := range messages {
				var body string
				(&event{message: message}).Unserialize(&body)
				assert.Equal(t, stream.bodies[index], body)
			}
		}
		flusher.Flush()
		assert.Len(t, first.XRange("flusher-events", "-", "+", 10), 2, "flush must not replay events")
	})
}
