package trixorm

import (
	"context"
	"testing"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedisResponseCompatibility(t *testing.T) {
	for _, value := range []interface{}{int(12), uint64(12), "12", []byte("12")} {
		assert.Equal(t, int64(12), redisXInfoInt64(value))
	}
	assert.Equal(t, "name", redisXInfoString([]byte("name")))
	assert.Empty(t, redisXInfoString(nil))
	assert.Equal(t, "12", redisXInfoString(12))
	assert.Equal(t, redis.XMessage{}, parseRedisXMessage(nil))
	assert.Equal(t, redis.XMessage{ID: "1-0", Values: map[string]interface{}{}}, parseRedisXMessage([]interface{}{"1-0", nil}))
	assert.Equal(t, &redis.XInfoStream{}, parseRedisXInfoStream(nil))
	assert.Empty(t, parseRedisXInfoGroups(nil))
	assert.Empty(t, parseRedisXInfoGroups([]interface{}{nil}))
}

func TestRedisLoggingDoesNotChangeCommandResults(t *testing.T) {
	engine := newRegressionRedisEngine(t, "redis_logged_commands")
	cache := engine.GetRedis()
	logger := &testLogHandler{}
	engine.RegisterQueryLogger(logger, false, true, false)
	cache.ZAdd("scores", &redis.Z{Score: 1, Member: "a"}, &redis.Z{Score: 2, Member: "b"}, &redis.Z{Score: 3, Member: "c"})
	assert.Equal(t, int64(1), cache.ZRemRangeByRank("scores", 0, 0))
	assert.Equal(t, []string{"b", "c"}, cache.ZRangeArgs(redis.ZRangeArgs{Key: "scores", Start: 0, Stop: -1}))
	assert.Equal(t, []redis.Z{{Score: 2, Member: "b"}, {Score: 3, Member: "c"}}, cache.ZRangeArgsWithScores(redis.ZRangeArgs{Key: "scores", Start: 0, Stop: -1}))
	assert.Positive(t, cache.PoolStats().TotalConns)
	operations := map[string]bool{}
	for _, entry := range logger.Logs {
		operations[entry["operation"].(string)] = true
	}
	assert.True(t, operations["ZREMRANGEBYRANK"])
	assert.True(t, operations["ZRANGE"])
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	subscription := cache.Subscribe("updates")
	defer func() { assert.NoError(t, subscription.Close()) }()
	_, err := subscription.Receive(ctx)
	require.NoError(t, err)
	sent, err := cache.PublishWithContext(ctx, "updates", "hello")
	require.NoError(t, err)
	assert.Equal(t, int64(1), sent)
	message, err := subscription.ReceiveMessage(ctx)
	require.NoError(t, err)
	assert.Equal(t, "hello", message.Payload)
}
