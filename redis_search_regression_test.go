package trixorm

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type regressionSearchEntity struct {
	ORM      `orm:"redisSearch=search"`
	ID       uint   `orm:"searchable;sortable"`
	Name     string `orm:"searchable=text"`
	Category string `orm:"searchable=tag"`
	Age      uint   `orm:"searchable"`
	Ignored  string
}

func TestRedisSearchNegativeFiltersAndEscaping(t *testing.T) {
	engine, cleanup := prepareTables(t, &Registry{}, 8, "search_negative", "2.0", &regressionSearchEntity{})
	defer cleanup()
	first := &regressionSearchEntity{Name: "alpha", Category: "east-zone:1", Age: 10}
	second := &regressionSearchEntity{Name: "beta", Category: "west", Age: 20}
	third := &regressionSearchEntity{Name: "alpha", Category: "north", Age: 30}
	engine.FlushMany(first, second, third)
	for _, test := range []struct {
		name  string
		query *RedisSearchQuery
		ids   []uint64
	}{
		{"combined negative filters", NewRedisSearchQuery().FilterNotInt("Age", 20).FilterNotString("Name", "beta").FilterNotTag("Category", "north"), []uint64{uint64(first.ID)}},
		{"exact string maps to escaped tag", NewRedisSearchQuery().FilterString("Category", "east-zone:1"), []uint64{uint64(first.ID)}},
		{"negative exact string maps to escaped tag", NewRedisSearchQuery().FilterNotString("Category", "east-zone:1"), []uint64{uint64(second.ID), uint64(third.ID)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			ids, total := engine.RedisSearchIDs(&regressionSearchEntity{}, test.query, NewPager(1, 10))
			assert.Equal(t, uint64(len(test.ids)), total)
			assert.ElementsMatch(t, test.ids, ids)
		})
	}
	for _, test := range []struct {
		name    string
		query   *RedisSearchQuery
		message string
	}{
		{"unknown field", NewRedisSearchQuery().FilterString("Unknown", "x"), "unknown field Unknown"},
		{"not searchable", NewRedisSearchQuery().FilterString("Ignored", "x"), "missing `searchable` tag for field Ignored"},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.PanicsWithError(t, test.message, func() { engine.RedisSearchIDs(&regressionSearchEntity{}, test.query, NewPager(1, 10)) })
		})
	}
	t.Run("non-exact negative text filter cannot target a tag", func(t *testing.T) {
		query := NewRedisSearchQuery().FilterManyReferenceNotIn("Category", 1)
		assert.PanicsWithError(t, "string filter on fields Category with type TAG not allowed", func() { engine.RedisSearchIDs(&regressionSearchEntity{}, query, NewPager(1, 10)) })
	})
}

func TestRedisSearchAggregateNegativeQueryArguments(t *testing.T) {
	search := extraRedisSearchForBuilder(t, "aggregate_negative")
	query := NewRedisSearchQuery().QueryRaw("*").FilterString("Name", "alpha").FilterNotInt("Age", 20).FilterNotTag("Category", "west").FilterNotString("Other", "beta").FilterGeo("Location", 23.3, 42.7, 5, "km")
	args := search.buildQueryArgs(query, []interface{}{"FT.AGGREGATE", "index"})
	require.Len(t, args, 9)
	assert.Equal(t, `* @Name:( "alpha" ) (@Age:[-inf (20] | @Age:[(20 +inf]) -@Category:{ west } -@Other:( "beta" )`, args[2])
	assert.Equal(t, []interface{}{"GEOFILTER", "Location", 23.3, 42.7, 5.0, "km"}, args[3:])
}

func TestRedisSearchGeoFiltersReturnNearbyDocuments(t *testing.T) {
	registry := &Registry{}
	registry.RegisterRedis("localhost:6382", "geo_regression", 0, "search")
	registry.RegisterRedis("localhost:6382", "geo_events", 15)
	index := NewRedisSearchIndex("geo", "search", []string{"geo:"})
	index.AddGeoField("Location", false, false)
	registry.RegisterRedisSearchIndex(index)
	validated, cleanup, err := registry.Validate()
	require.NoError(t, err)
	t.Cleanup(cleanup)
	engine := validated.CreateEngine()
	engine.GetRedis("search").FlushDB()
	for _, alter := range engine.GetRedisSearchIndexAlters() {
		alter.Execute()
	}
	pusher := engine.NewRedisSearchIndexPusher("search")
	pusher.NewDocument("geo:near")
	pusher.SetGeo("Location", 23.3219, 42.6977)
	pusher.PushDocument()
	pusher.NewDocument("geo:far")
	pusher.SetGeo("Location", 27.9147, 43.2141)
	pusher.PushDocument()
	pusher.Flush()
	total, keys := engine.GetRedisSearch("search").SearchKeys("geo", NewRedisSearchQuery().FilterGeo("Location", 23.3219, 42.6977, 5, "km"), NewPager(1, 10))
	assert.Equal(t, uint64(1), total)
	assert.Equal(t, []string{"geo:near"}, keys)
}
