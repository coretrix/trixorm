package trixorm

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRedisStreamStatisticsPendingEvents(t *testing.T) {
	registry := &Registry{}
	registry.RegisterRedis("localhost:6382", "stream-statistics", 15)
	registry.RegisterRedisStream("events", "default", []string{"older", "newer"})
	registry.RegisterRedisStream("empty", "default", []string{"unused"})
	validated, cleanup, err := registry.Validate()
	require.NoError(t, err)
	t.Cleanup(cleanup)
	engine := validated.CreateEngine()
	cache := engine.GetRedis()
	cache.FlushDB()
	broker := engine.GetEventBroker()

	t.Run("unknown stream and group have no statistics", func(t *testing.T) {
		assert.Nil(t, broker.GetStreamStatistics("unknown"))
		assert.Empty(t, broker.GetStreamsStatistics("unknown"))
		assert.Equal(t, &RedisStreamGroupStatistics{Group: "missing"}, broker.GetStreamGroupStatistics("unknown", "missing"))
	})

	now := time.Now()
	var ids []string
	for _, age := range []time.Duration{2 * time.Minute, 90 * time.Second, 30 * time.Second} {
		id := strconv.FormatInt(now.Add(-age).UnixMilli(), 10) + "-0"
		_, err := cache.client.XAdd(context.Background(), &redis.XAddArgs{
			Stream: cache.addNamespacePrefix("events"), ID: id, Values: map[string]interface{}{"body": id},
		}).Result()
		require.NoError(t, err)
		ids = append(ids, id)
	}
	cache.XGroupCreate("events", "older", "0")
	cache.XGroupCreate("events", "newer", ids[1])
	for _, reader := range []struct{ group, consumer, id string }{
		{"older", "first-consumer", ids[0]},
		{"older", "second-consumer", ids[1]},
		{"newer", "third-consumer", ids[2]},
	} {
		messages := cache.XReadGroup(context.Background(), &redis.XReadGroupArgs{
			Group: reader.group, Consumer: reader.consumer, Streams: []string{"events", ">"}, Count: 1, Block: -1,
		})
		require.Len(t, messages, 1)
		require.Len(t, messages[0].Messages, 1)
		require.Equal(t, reader.id, messages[0].Messages[0].ID)
	}

	t.Run("pending statistics reflect groups consumers and oldest event", func(t *testing.T) {
		stats := broker.GetStreamStatistics("events")
		require.NotNil(t, stats)
		assert.Equal(t, "events", stats.Stream)
		assert.Equal(t, "default", stats.RedisPool)
		assert.Equal(t, uint64(3), stats.Len)
		assert.InDelta(t, 120, stats.OldestEventSeconds, 5)
		require.Len(t, stats.Groups, 2)
		groups := map[string]*RedisStreamGroupStatistics{}
		for _, group := range stats.Groups {
			groups[group.Group] = group
		}
		older := groups["older"]
		require.NotNil(t, older)
		assert.Equal(t, uint64(2), older.Pending)
		assert.Equal(t, ids[0], older.LowerID)
		assert.InDelta(t, 120, older.LowerDuration.Seconds(), 5)
		assert.Equal(t, ids[1], older.LastDeliveredID)
		assert.InDelta(t, 90, older.LastDeliveredDuration.Seconds(), 5)
		consumers := map[string]uint64{}
		for _, consumer := range older.Consumers {
			consumers[consumer.Name] = consumer.Pending
		}
		assert.Equal(t, map[string]uint64{"first-consumer": 1, "second-consumer": 1}, consumers)
		newer := broker.GetStreamGroupStatistics("events", "newer")
		assert.Equal(t, uint64(1), newer.Pending)
		assert.Equal(t, ids[2], newer.LowerID)
		assert.InDelta(t, 30, newer.LowerDuration.Seconds(), 5)
		require.Len(t, newer.Consumers, 1)
		assert.Equal(t, &RedisStreamConsumerStatistics{Name: "third-consumer", Pending: 1}, newer.Consumers[0])
	})

	t.Run("unfiltered statistics include every registered stream", func(t *testing.T) {
		stats := broker.GetStreamsStatistics()
		require.Len(t, stats, 4)
		streams := map[string]uint64{}
		for _, stream := range stats {
			streams[stream.Stream] = stream.Len
		}
		assert.Equal(t, map[string]uint64{
			"events": 3, "empty": 0, LazyChannelName: 0, RedisStreamGarbageCollectorChannelName: 0,
		}, streams)
		assert.Equal(t, &RedisStreamGroupStatistics{Group: "missing", Lag: 3}, broker.GetStreamGroupStatistics("events", "missing"))
	})

	t.Run("acknowledged events are no longer pending", func(t *testing.T) {
		require.Equal(t, int64(2), cache.XAck("events", "older", ids[0], ids[1]))
		require.Equal(t, int64(1), cache.XAck("events", "newer", ids[2]))
		stats := broker.GetStreamStatistics("events")
		require.NotNil(t, stats)
		assert.Zero(t, stats.OldestEventSeconds)
		for _, group := range stats.Groups {
			assert.Zero(t, group.Pending)
			assert.Empty(t, group.LowerID)
			assert.Zero(t, group.LowerDuration)
			assert.Empty(t, group.Consumers)
		}
	})
}

func TestRedisStreamIDToSince(t *testing.T) {
	now := time.Date(2026, time.December, 24, 12, 0, 0, 0, time.UTC)
	for _, delta := range []time.Duration{-time.Minute, time.Minute} {
		eventTime := now.Add(delta)
		id := strconv.FormatInt(eventTime.UnixMilli(), 10) + "-42"
		duration, timestamp := redisStreamIDToSince(id, now)
		assert.True(t, timestamp.Equal(eventTime))
		if delta < 0 {
			assert.Equal(t, -delta, duration)
		} else {
			assert.Zero(t, duration, "future IDs must not produce a negative duration")
		}
	}
	for _, id := range []string{"", "0-0"} {
		before := time.Now()
		duration, timestamp := redisStreamIDToSince(id, now)
		assert.Zero(t, duration)
		assert.False(t, timestamp.Before(before))
		assert.False(t, timestamp.After(time.Now()))
	}
}
