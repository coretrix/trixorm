package lru_test

import (
	"testing"

	"github.com/coretrix/trixorm/internal/lru"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestZeroValueCacheAndReuse(t *testing.T) {
	var cache lru.Cache
	assert.Zero(t, cache.Len())
	value, found := cache.Get("missing")
	assert.False(t, found)
	assert.Nil(t, value)
	assert.NotPanics(t, func() { cache.Remove("missing"); cache.RemoveOldest(); cache.Clear() })
	cache.Add("first", "value")
	value, found = cache.Get("first")
	require.True(t, found)
	assert.Equal(t, "value", value)
	assert.Equal(t, 1, cache.Len())
	cache.Clear()
	assert.Zero(t, cache.Len())
	value, found = cache.Get("first")
	assert.False(t, found)
	assert.Nil(t, value)
	cache.Add("reused", "new value")
	value, found = cache.Get("reused")
	require.True(t, found)
	assert.Equal(t, "new value", value)
}

func TestGetPromotesEntryBeforeEviction(t *testing.T) {
	cache := lru.New(2)
	cache.Add("first", 1)
	cache.Add("second", 2)
	value, found := cache.Get("first")
	require.True(t, found)
	assert.Equal(t, 1, value)
	cache.Add("third", 3)
	_, found = cache.Get("second")
	assert.False(t, found, "reading first must make second the least recently used entry")
	value, found = cache.Get("first")
	require.True(t, found)
	assert.Equal(t, 1, value)
	value, found = cache.Get("third")
	require.True(t, found)
	assert.Equal(t, 3, value)
	assert.Equal(t, 2, cache.Len())
}

func TestUpdatePromotesEntryWithoutEviction(t *testing.T) {
	cache := lru.New(2)
	var evicted []lru.Key
	cache.OnEvicted = func(key lru.Key, _ interface{}) { evicted = append(evicted, key) }
	cache.Add("first", "old")
	cache.Add("second", "second")
	cache.Add("first", "updated")
	assert.Equal(t, 2, cache.Len())
	assert.Empty(t, evicted, "updating an existing entry must not evict it")
	cache.Add("third", "third")
	assert.Equal(t, []lru.Key{"second"}, evicted)
	value, found := cache.Get("first")
	require.True(t, found)
	assert.Equal(t, "updated", value)
}

func TestRemovalCallbacksCarryValuesAndRunOnce(t *testing.T) {
	cache := lru.New(1)
	type eviction struct {
		key   lru.Key
		value interface{}
	}
	var evictions []eviction
	cache.OnEvicted = func(key lru.Key, value interface{}) { evictions = append(evictions, eviction{key, value}) }
	cache.Remove("missing")
	cache.RemoveOldest()
	assert.Empty(t, evictions)
	assert.Zero(t, cache.Len())
	cache.Add("first", 10)
	cache.Add("second", 20)
	assert.Equal(t, []eviction{{"first", 10}}, evictions)
	cache.Remove("second")
	cache.Remove("second")
	assert.Equal(t, []eviction{{"first", 10}, {"second", 20}}, evictions)
	cache.Add("third", 30)
	cache.RemoveOldest()
	cache.RemoveOldest()
	assert.Equal(t, []eviction{{"first", 10}, {"second", 20}, {"third", 30}}, evictions)
	assert.Zero(t, cache.Len())
}

func TestClearNotifiesEveryEntryAndPreservesCallback(t *testing.T) {
	cache := lru.New(2)
	evicted := map[lru.Key]interface{}{}
	notifications := 0
	cache.OnEvicted = func(key lru.Key, value interface{}) { evicted[key] = value; notifications++ }
	cache.Add("first", 1)
	cache.Add("second", 2)
	cache.Clear()
	assert.Equal(t, map[lru.Key]interface{}{"first": 1, "second": 2}, evicted)
	assert.Equal(t, 2, notifications)
	assert.Zero(t, cache.Len())
	cache.Clear()
	assert.Equal(t, 2, notifications, "clearing twice must not notify entries twice")
	cache.Add("reused", 3)
	cache.RemoveOldest()
	assert.Equal(t, 3, notifications)
	assert.Equal(t, 3, evicted["reused"])
	assert.Equal(t, 2, cache.MaxEntries)
}

func TestZeroLimitDoesNotEvict(t *testing.T) {
	cache := lru.New(0)
	evicted := 0
	cache.OnEvicted = func(_ lru.Key, _ interface{}) { evicted++ }
	for index := 0; index < 256; index++ {
		cache.Add(index, index*2)
	}
	assert.Equal(t, 256, cache.Len())
	assert.Zero(t, evicted)
	for index := 0; index < 256; index++ {
		value, found := cache.Get(index)
		require.True(t, found)
		assert.Equal(t, index*2, value)
	}
}

func TestNilValuesAndComparableKeys(t *testing.T) {
	cache := lru.New(0)
	cache.Add(nil, nil)
	value, found := cache.Get(nil)
	require.True(t, found, "a cached nil must be distinguishable from a cache miss")
	assert.Nil(t, value)
	type cacheKey struct {
		tenantID int
		name     string
	}
	key := cacheKey{tenantID: 7, name: "entry"}
	cache.Add(key, []string{"first", "second"})
	value, found = cache.Get(cacheKey{tenantID: 7, name: "entry"})
	require.True(t, found)
	assert.Equal(t, []string{"first", "second"}, value)
	cache.Remove(key)
	_, found = cache.Get(key)
	assert.False(t, found)
	cache.Remove(nil)
	assert.Zero(t, cache.Len())
}
