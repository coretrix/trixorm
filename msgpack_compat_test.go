package trixorm

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/go-redis/redis/v8"
	"github.com/shamaton/msgpack/v3"
	"github.com/stretchr/testify/require"
)

type legacyMessagePackFixture struct {
	Name    string `json:"name"`
	Payload string `json:"payload"`
	Decoded string `json:"decoded"`
}

func loadLegacyMessagePackFixtures(testingContext *testing.T) []legacyMessagePackFixture {
	testingContext.Helper()
	contents, err := os.ReadFile("testdata/msgpack_v1_fixtures.json")
	require.NoError(testingContext, err)
	var fixtures []legacyMessagePackFixture
	require.NoError(testingContext, json.Unmarshal(contents, &fixtures))
	return fixtures
}

func TestMessagePackReadsLegacyRedisData(testingContext *testing.T) {
	for _, fixture := range loadLegacyMessagePackFixtures(testingContext) {
		testingContext.Run(fixture.Name, func(testingContext *testing.T) {
			payload, err := hex.DecodeString(fixture.Payload)
			require.NoError(testingContext, err)
			var decoded interface{}
			require.NoError(testingContext, msgpack.Unmarshal(payload, &decoded))
			require.Equal(testingContext, fixture.Decoded, fmt.Sprintf("%#v", decoded))
		})
	}
}

func TestMessagePackReadsLegacyEvent(testingContext *testing.T) {
	for _, fixture := range loadLegacyMessagePackFixtures(testingContext) {
		if fixture.Name != "event_struct" {
			continue
		}
		payload, err := hex.DecodeString(fixture.Payload)
		require.NoError(testingContext, err)
		legacyEvent := &event{message: redis.XMessage{Values: map[string]interface{}{"s": string(payload)}}}
		var decoded struct {
			Name   string
			Count  int64
			Bytes  []byte
			Nested []string
		}
		legacyEvent.Unserialize(&decoded)
		require.Equal(testingContext, "legacy", decoded.Name)
		require.Equal(testingContext, int64(-900), decoded.Count)
		require.Equal(testingContext, []byte{1, 2, 3}, decoded.Bytes)
		require.Equal(testingContext, []string{"first", "second"}, decoded.Nested)
		return
	}
	testingContext.Fatal("missing legacy event fixture")
}

func TestMessagePackPreservesLegacyTimeZone(testingContext *testing.T) {
	location, err := time.LoadLocation("Europe/Sofia")
	require.NoError(testingContext, err)
	previousLocation := time.Local
	time.Local = location
	testingContext.Cleanup(func() { time.Local = previousLocation })

	// These LogQueueValue-shaped payloads were encoded with msgpack v1.2.1.
	for _, fixture := range []struct {
		name    string
		payload string
		month   time.Month
	}{
		{"winter", "81a755706461746564d6ff6968baa0", time.January},
		{"summer", "81a755706461746564d6ff6a574c10", time.July},
	} {
		testingContext.Run(fixture.name, func(testingContext *testing.T) {
			payload, err := hex.DecodeString(fixture.payload)
			require.NoError(testingContext, err)
			legacyEvent := &event{message: redis.XMessage{Values: map[string]interface{}{"s": string(payload)}}}
			var decoded LogQueueValue
			legacyEvent.Unserialize(&decoded)
			want := time.Date(2026, fixture.month, 15, 12, 0, 0, 0, location)
			require.True(testingContext, want.Equal(decoded.Updated))
			require.Same(testingContext, location, decoded.Updated.Location())
			require.Equal(testingContext, want.Format(timeFormat), decoded.Updated.Format(timeFormat))
		})
	}
}

func TestMessagePackRejectsTruncatedExtensions(testingContext *testing.T) {
	for extensionCode, payloadLength := range map[byte]int{0xd4: 1, 0xd5: 2, 0xd6: 4, 0xd7: 8, 0xd8: 16} {
		complete := make([]byte, payloadLength+2)
		complete[0] = extensionCode
		complete[1] = 0xff
		for length := 0; length < len(complete); length++ {
			testingContext.Run(fmt.Sprintf("%x/%d", extensionCode, length), func(testingContext *testing.T) {
				require.NotPanics(testingContext, func() {
					var generic interface{}
					require.Error(testingContext, msgpack.Unmarshal(complete[:length], &generic))
					var timestamp time.Time
					require.Error(testingContext, msgpack.Unmarshal(complete[:length], &timestamp))
				})
			})
		}
	}
}

func TestMessagePackRejectsMalformedContainers(testingContext *testing.T) {
	malformed := [][]byte{
		{0xc1}, {0xc6, 0xff, 0xff, 0xff, 0xff}, {0xdb, 0xff, 0xff, 0xff, 0xff},
		{0xdd, 0xff, 0xff, 0xff, 0xff}, {0xdf, 0xff, 0xff, 0xff, 0xff},
		{0x81, 0x90, 0xc0}, {0x91}, {0xd9, 0x02, 'x'}, {0xc4, 0x02, 'x'},
	}
	for _, payload := range malformed {
		testingContext.Run(hex.EncodeToString(payload), func(testingContext *testing.T) {
			require.NotPanics(testingContext, func() {
				var decoded interface{}
				require.Error(testingContext, msgpack.Unmarshal(payload, &decoded))
			})
		})
	}
	for _, payload := range [][]byte{{0xa1, 'x'}, {0xc4, 1, 'x'}} {
		require.NotPanics(testingContext, func() {
			var decoded []int
			require.Error(testingContext, msgpack.Unmarshal(payload, &decoded))
		})
	}
}

func createMessagePackTestEngine(testingContext *testing.T) *Engine {
	testingContext.Helper()
	registry := &Registry{}
	registry.RegisterRedis("localhost:6382", "", 15)
	validated, cleanup, err := registry.Validate()
	require.NoError(testingContext, err)
	testingContext.Cleanup(cleanup)
	engine := validated.CreateEngine()
	engine.GetRedis().FlushDB()
	return engine
}

func TestRedisCacheReadsLegacyMessagePack(testingContext *testing.T) {
	engine := createMessagePackTestEngine(testingContext)
	for _, fixture := range loadLegacyMessagePackFixtures(testingContext) {
		payload, err := hex.DecodeString(fixture.Payload)
		require.NoError(testingContext, err)
		engine.GetRedis().Set(fixture.Name, string(payload), 60)
		decoded := engine.GetRedis().GetSet(fixture.Name, 60, func() interface{} {
			testingContext.Fatal("legacy cache entry should be decoded without regeneration")
			return nil
		})
		require.Equal(testingContext, fixture.Decoded, fmt.Sprintf("%#v", decoded))
	}
}

func TestLazyFlushSampleSkipsInvalidMessagePack(testingContext *testing.T) {
	engine := createMessagePackTestEngine(testingContext)
	engine.GetRedis().xAdd(LazyChannelName, []string{"s", string([]byte{0xd8, 0xff})})
	require.NotPanics(testingContext, func() {
		require.Empty(testingContext, NewBackgroundConsumer(engine).GetLazyFlushEventsSample(10))
	})
}

func TestMessagePackPreservesLegacyArrayEncoding(testingContext *testing.T) {
	for _, fixture := range loadLegacyMessagePackFixtures(testingContext) {
		if fixture.Name != "cache_primitives" && fixture.Name != "numeric_boundaries" && fixture.Name != "empty_values" {
			continue
		}
		testingContext.Run(fixture.Name, func(testingContext *testing.T) {
			legacyPayload, err := hex.DecodeString(fixture.Payload)
			require.NoError(testingContext, err)
			var decoded interface{}
			require.NoError(testingContext, msgpack.Unmarshal(legacyPayload, &decoded))
			encoded, err := msgpack.Marshal(decoded)
			require.NoError(testingContext, err)
			require.Equal(testingContext, legacyPayload, encoded)
		})
	}
}

func FuzzMessagePackDecode(fuzzingContext *testing.F) {
	for _, payload := range [][]byte{
		{0xc0}, {0x90}, {0x80}, {0xd4}, {0xd8, 0xff}, {0xc6, 0xff, 0xff, 0xff, 0xff},
		{0xdb, 0xff, 0xff, 0xff, 0xff}, {0x81, 0x90, 0xc0},
	} {
		fuzzingContext.Add(payload)
	}
	fuzzingContext.Fuzz(func(testingContext *testing.T, payload []byte) {
		if len(payload) > 65536 {
			testingContext.Skip()
		}
		var decoded interface{}
		_ = msgpack.Unmarshal(payload, &decoded)
	})
}
