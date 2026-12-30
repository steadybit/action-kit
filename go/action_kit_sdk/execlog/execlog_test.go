// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 Steadybit GmbH

package execlog

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// captureLog sends the extension's log to a buffer for the duration of the test.
func captureLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	previousLogger, previousLevel := log.Logger, zerolog.GlobalLevel()
	log.Logger = zerolog.New(zerolog.SyncWriter(&buf))
	zerolog.SetGlobalLevel(zerolog.DebugLevel)
	t.Cleanup(func() {
		log.Logger = previousLogger
		zerolog.SetGlobalLevel(previousLevel)
	})
	return &buf
}

func texts(messages action_kit_api.Messages) []string {
	result := make([]string, 0, len(messages))
	for _, m := range messages {
		result = append(result, fmt.Sprintf("%s: %s", *m.Level, m.Message))
	}
	return result
}

func TestLines_reach_the_extension_log_and_the_execution_log(t *testing.T) {
	buf := captureLog(t)
	executionId := uuid.New()
	ctx := WithCollector(context.Background(), executionId, "com.example.scale")

	Debug(ctx, "replicas read")
	Info(ctx, "Scaling deployment %s/%s from %d to %d replicas", "shop", "checkout", 3, 0)
	Warn(ctx, "An HPA targets deployment shop/checkout")
	Error(ctx, "Failed to read the HPA")

	messages := Collected(ctx)
	assert.Equal(t, []string{
		"info: Scaling deployment shop/checkout from 3 to 0 replicas",
		"warn: An HPA targets deployment shop/checkout",
		"error: Failed to read the HPA",
	}, texts(messages), "debug lines only go to the extension's log")
	for _, m := range messages {
		assert.Nil(t, m.Timestamp, "the agent stamps the line when it receives it, keeping the order")
	}

	podLog := buf.String()
	assert.Contains(t, podLog, `"level":"debug"`)
	assert.Contains(t, podLog, `"message":"replicas read"`)
	assert.Contains(t, podLog, `"level":"info","actionId":"com.example.scale","executionId":"`+executionId.String()+`","message":"Scaling deployment shop/checkout from 3 to 0 replicas"`)
	assert.Contains(t, podLog, `"level":"warn"`)
	assert.Contains(t, podLog, `"level":"error"`)
}

func TestText_without_arguments_is_kept_as_it_is(t *testing.T) {
	captureLog(t)
	ctx := WithCollector(context.Background(), uuid.New(), "a")
	Info(ctx, "100% of the requests failed")
	assert.Equal(t, []string{"info: 100% of the requests failed"}, texts(Collected(ctx)))
}

func TestWithout_a_collector_lines_only_go_to_the_extension_log(t *testing.T) {
	buf := captureLog(t)
	ctx := context.Background()
	Info(ctx, "Discovered %d targets", 3)
	Error(ctx, "Discovery failed")
	assert.Nil(t, Collected(ctx))
	assert.Contains(t, buf.String(), "Discovered 3 targets")
	assert.Contains(t, buf.String(), "Discovery failed")
}

func TestThe_same_line_is_sent_once_per_call(t *testing.T) {
	buf := captureLog(t)
	ctx := WithCollector(context.Background(), uuid.New(), "a")
	Info(ctx, "Waiting for pod shop/checkout-1")
	Info(ctx, "Waiting for pod shop/checkout-1")
	Warn(ctx, "Waiting for pod shop/checkout-1")
	assert.Equal(t, []string{"info: Waiting for pod shop/checkout-1", "warn: Waiting for pod shop/checkout-1"}, texts(Collected(ctx)))
	assert.Equal(t, 3, bytes.Count(buf.Bytes(), []byte("Waiting for pod")), "the extension's log gets every line")
}

func TestInfo_lines_beyond_the_limit_are_left_out_warnings_and_errors_never(t *testing.T) {
	captureLog(t)
	ctx := WithCollector(context.Background(), uuid.New(), "a")
	for i := 1; i <= MaxInfoMessages+5; i++ {
		Info(ctx, "Evicted pod %d", i)
	}
	Warn(ctx, "A PDB blocks the eviction of pod 26")
	Error(ctx, "Failed to evict pod 27")

	got := texts(Collected(ctx))
	require.Len(t, got, MaxInfoMessages+3)
	assert.Equal(t, "info: Evicted pod 1", got[0])
	assert.Equal(t, fmt.Sprintf("info: Evicted pod %d", MaxInfoMessages), got[MaxInfoMessages-1])
	assert.Equal(t, []string{
		"warn: A PDB blocks the eviction of pod 26",
		"error: Failed to evict pod 27",
		"info: 5 more lines are only in the extension's log",
	}, got[MaxInfoMessages:])
}

func TestOne_left_out_line_is_named_in_the_singular(t *testing.T) {
	captureLog(t)
	ctx := WithCollector(context.Background(), uuid.New(), "a")
	for i := 0; i <= MaxInfoMessages; i++ {
		Info(ctx, "line %d", i)
	}
	got := texts(Collected(ctx))
	assert.Equal(t, "info: 1 more line is only in the extension's log", got[len(got)-1])
}

func TestCollected_starts_over(t *testing.T) {
	captureLog(t)
	ctx := WithCollector(context.Background(), uuid.New(), "a")
	for i := 0; i < MaxInfoMessages+1; i++ {
		Info(ctx, "line %d", i)
	}
	Collected(ctx)
	assert.Nil(t, Collected(ctx))
	Info(ctx, "line 0")
	assert.Equal(t, []string{"info: line 0"}, texts(Collected(ctx)), "lines and the limit count anew")
}

func TestConcurrent_lines_are_all_collected(t *testing.T) {
	captureLog(t)
	ctx := WithCollector(context.Background(), uuid.New(), "a")
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			Warn(ctx, "target %d", i)
		}(i)
	}
	wg.Wait()
	assert.Len(t, Collected(ctx), 10)
}
