package trixorm

import (
	"errors"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type regressionAckEvent struct {
	Event
	acknowledged bool
}

func (e *regressionAckEvent) Ack() { e.acknowledged = true }

func TestBackgroundConsumerMalformedSamples(t *testing.T) {
	engine := newRegressionRedisEngine(t, "lazy_samples")
	broker := engine.GetEventBroker()
	broker.Publish(LazyChannelName, nil, "kind", "no body")
	for _, body := range []interface{}{
		map[string]interface{}{"other": 1},
		map[string]interface{}{"q": "invalid"},
		map[string]interface{}{"q": []interface{}{}},
		map[string]interface{}{"q": []interface{}{"invalid"}},
		map[string]interface{}{"q": []interface{}{[]interface{}{"default"}}},
	} {
		broker.Publish(LazyChannelName, body)
	}
	id := broker.Publish(LazyChannelName, map[string]interface{}{"q": []interface{}{[]interface{}{"default", "SELECT 1"}}})
	assert.Equal(t, []string{id + "|SELECT 1"}, NewBackgroundConsumer(engine).GetLazyFlushEventsSample(100))
}

func TestBackgroundConsumerErrorResolverAcknowledgement(t *testing.T) {
	engine, cleanup := prepareTables(t, &Registry{}, 8, "lazy_error", "2.0", &dbEntity{})
	defer cleanup()
	invalid := map[string]interface{}{"q": []interface{}{[]interface{}{"default", "INVALID QUERY"}}, "o": "u"}
	t.Run("unresolved errors do not acknowledge the event", func(t *testing.T) {
		consumer := NewBackgroundConsumer(engine)
		called := false
		consumer.RegisterLazyFlushQueryErrorResolver(func(_ *Engine, _ *DB, _ string, err *mysql.MySQLError) error {
			called = true
			return err
		})
		event := &regressionAckEvent{}
		var panicValue interface{}
		func() { defer func() { panicValue = recover() }(); consumer.handleLazy(event, invalid) }()
		var sqlError *mysql.MySQLError
		require.IsType(t, sqlError, panicValue)
		assert.Equal(t, uint16(1064), panicValue.(*mysql.MySQLError).Number)
		assert.True(t, called)
		assert.False(t, event.acknowledged)
	})
	t.Run("first accepting resolver allows acknowledgement", func(t *testing.T) {
		consumer := NewBackgroundConsumer(engine)
		var calls []string
		consumer.RegisterLazyFlushQueryErrorResolver(func(_ *Engine, _ *DB, query string, err *mysql.MySQLError) error {
			calls = append(calls, "reject")
			assert.Equal(t, "INVALID QUERY", query)
			assert.Equal(t, uint16(1064), err.Number)
			return err
		})
		consumer.RegisterLazyFlushQueryErrorResolver(func(_ *Engine, _ *DB, _ string, _ *mysql.MySQLError) error {
			calls = append(calls, "accept")
			return nil
		})
		event := &regressionAckEvent{}
		require.NotPanics(t, func() { consumer.handleLazy(event, invalid) })
		assert.True(t, event.acknowledged)
		assert.Equal(t, []string{"reject", "accept"}, calls)
		assert.False(t, consumer.resolveLazyFlushQueryError(engine.GetMysql(), "SELECT", errors.New("network")))
		assert.Equal(t, []string{"reject", "accept"}, calls, "non-MySQL errors must not be sent to SQL resolvers")
	})
	t.Run("successful non-insert query acknowledges the event", func(t *testing.T) {
		consumer := NewBackgroundConsumer(engine)
		event := &regressionAckEvent{}
		require.NotPanics(t, func() {
			consumer.handleLazy(event, map[string]interface{}{"q": []interface{}{[]interface{}{"default", "UPDATE dbEntity SET Name = 'ok' WHERE ID = 0"}}, "o": "u"})
		})
		assert.True(t, event.acknowledged)
	})
}
