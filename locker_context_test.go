package trixorm

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/go-redsync/redsync/v4"
	"github.com/hashicorp/go-multierror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newRegressionRedisEngine(t *testing.T, namespace string) *Engine {
	t.Helper()
	registry := &Registry{}
	registry.RegisterRedis("localhost:6382", namespace, 15)
	validated, cleanup, err := registry.Validate()
	require.NoError(t, err)
	t.Cleanup(cleanup)
	engine := validated.CreateEngine()
	engine.GetRedis().FlushDB()
	return engine
}

func TestLockerContextAndExpiry(t *testing.T) {
	engine := newRegressionRedisEngine(t, "locker_context")
	cache := engine.GetRedis()
	locker := cache.GetLocker()
	t.Run("canceled context does not acquire a lock", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		lock, obtained := locker.ObtainContext(ctx, "canceled", time.Minute, 0)
		assert.False(t, obtained)
		assert.Nil(t, lock)
		assert.Zero(t, cache.Exists("canceled"))
	})
	t.Run("expired lock can be released without a panic", func(t *testing.T) {
		lock, obtained := locker.Obtain("expired", time.Minute, 0)
		require.True(t, obtained)
		require.NoError(t, cache.client.PExpire(context.Background(), lock.key, -time.Second).Err())
		assert.NotPanics(t, lock.Release)
		replacement, obtained := locker.Obtain("expired", time.Minute, 0)
		require.True(t, obtained)
		replacement.Release()
	})
	t.Run("canceled refresh reports loss of ownership", func(t *testing.T) {
		lock, obtained := locker.Obtain("refresh", time.Minute, 0)
		require.True(t, obtained)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		assert.False(t, lock.Refresh(ctx))
		assert.False(t, lock.Refresh(context.Background()))
		cache.Del("refresh")
	})
}

func TestLockerWrappedContextErrors(t *testing.T) {
	for _, test := range []struct {
		name                          string
		err                           error
		contextFailure, obtainFailure bool
	}{
		{"canceled", context.Canceled, true, true},
		{"deadline", context.DeadlineExceeded, true, true},
		{"nested multierror", fmt.Errorf("redis: %w", multierror.Append(nil, errors.New("network"), multierror.Append(nil, context.Canceled))), true, true},
		{"failed obtain", redsync.ErrFailed, false, true},
		{"unrelated multierror", multierror.Append(nil, errors.New("network")), false, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.contextFailure, isLockContextError(test.err))
			assert.Equal(t, test.obtainFailure, isLockObtainFailure(test.err))
		})
	}
}
