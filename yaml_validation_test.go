package trixorm

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestYamlRejectsInvalidRedisOptions(t *testing.T) {
	for _, test := range []struct {
		name, option string
		value        interface{}
	}{
		{"negative pool size", "pool_size", -1},
		{"string idle count", "min_idle_conns", "2"},
		{"negative retries", "max_retries", -1},
		{"fifo must be boolean", "pool_fifo", "true"},
		{"timeout must be string", "dial_timeout", 5},
		{"invalid duration", "read_timeout", "tomorrow"},
		{"zero duration", "write_timeout", "0s"},
		{"negative duration", "pool_timeout", "-1s"},
	} {
		t.Run(test.name, func(t *testing.T) {
			config := map[string]interface{}{"default": map[string]interface{}{
				"redis": "localhost:6382:15", "redis_options": map[string]interface{}{test.option: test.value},
			}}
			assert.PanicsWithError(t, fmt.Sprintf("redis option default.%s '%v' is not valid", test.option, test.value), func() { NewRegistry().InitByYaml(config) })
		})
	}
	t.Run("sentinel cannot use standalone options", func(t *testing.T) {
		assert.PanicsWithError(t, "redis_options for default are only supported with redis", func() {
			NewRegistry().InitByYaml(map[string]interface{}{"default": map[string]interface{}{
				"sentinel":      map[string]interface{}{"master:15": []interface{}{"localhost:26379"}},
				"redis_options": map[string]interface{}{"pool_size": 2},
			}})
		})
	})
	for _, sentinel := range []bool{false, true} {
		config := map[string]interface{}{"redis": "localhost:6382:15?password=%zz"}
		name := "invalid redis URI escape"
		expected := "redis uri 'localhost:6382:15?password=%zz' is not valid"
		if sentinel {
			name = "invalid sentinel URI escape"
			expected = "sentinel uri 'master' is not valid"
			config = map[string]interface{}{"sentinel": map[string]interface{}{"master:15?password=%zz": []interface{}{"localhost:26379"}}}
		}
		t.Run(name, func(t *testing.T) {
			assert.PanicsWithError(t, expected, func() { NewRegistry().InitByYaml(map[string]interface{}{"default": config}) })
		})
	}
}
