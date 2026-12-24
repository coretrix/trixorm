//go:build known_redis_namespace_regressions

package trixorm

// Run separately to reproduce the existing XRead namespace bug:
// go test -tags known_redis_namespace_regressions -run '^TestXReadNamespaceRegression$' .

import (
	"testing"

	"github.com/go-redis/redis/v8"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestXReadNamespaceRegression(t *testing.T) {
	engine := newRegressionRedisEngine(t, "xread_namespace")
	cache := engine.GetRedis()
	id := cache.xAdd("events", []string{"body", "hello"})
	args := &redis.XReadArgs{Streams: []string{"events", "0-0"}, Count: 1, Block: -1}
	var messages []redis.XStream
	require.NotPanics(t, func() { messages = cache.XRead(args) }, "namespace must be added to stream names, not stream IDs")
	assert.Equal(t, "0-0", args.Streams[1])
	require.Len(t, messages, 1)
	require.Len(t, messages[0].Messages, 1)
	assert.Equal(t, id, messages[0].Messages[0].ID)
}
