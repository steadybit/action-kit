package action_kit_sdk

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/stretchr/testify/assert"
)

// TestMonitorHeartbeat_restart_does_not_leak_goroutines verifies that repeatedly starting a
// heartbeat monitor for the same execution id (e.g. a retried Start) replaces and stops the
// previous monitor rather than leaking its goroutines. Each monitor spins two goroutines;
// without the Swap-and-Stop they would accumulate.
func TestMonitorHeartbeat_restart_does_not_leak_goroutines(t *testing.T) {
	id := uuid.New()
	base := runtime.NumGoroutine()
	for range 50 {
		monitorHeartbeatWithCallback(id, time.Hour, time.Hour, func() {})
	}
	stopMonitorHeartbeat(id)
	assert.Eventually(t, func() bool {
		return runtime.NumGoroutine() <= base+4
	}, 2*time.Second, 20*time.Millisecond, "restarting the monitor must not leak goroutines")
}

// TestStopEvents_concurrent_access exercises markAsStopped (write) and getStopEvent (read)
// from many goroutines, mirroring the HTTP stop/status handlers, the heartbeat-timeout
// goroutine and the signal handler racing on the shared stopEvents slice. Run under -race.
func TestStopEvents_concurrent_access(t *testing.T) {
	var wg sync.WaitGroup
	for range 100 {
		id := uuid.New()
		wg.Add(2)
		go func() { defer wg.Done(); markAsStopped(id, "test") }()
		go func() { defer wg.Done(); _ = getStopEvent(id) }()
	}
	wg.Wait()
}

// This test reproduced an issue in which new heartbeats
// would not be processed anymore and led to a stop of the experiment.
func TestHeartbeat_should_not_timeout(t *testing.T) {
	stop := make(chan any)
	id, err := uuid.NewUUID()
	assert.NoError(t, err)

	monitorHeartbeatWithCallback(id, 1*time.Second, 4*time.Second, func() {
		stop <- nil
	})

	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(1 * time.Second):
				recordHeartbeat(id)
			}
		}
	}()

	select {
	case _, ok := <-stop:
		if ok {
			assert.Fail(t, "heartbeat close called")
		}
	case <-time.After(10 * time.Second):
		close(stop)
	}
}

type countingStopAction struct {
	stops   int
	stopErr error
}

func (a *countingStopAction) NewEmptyState() struct{} { return struct{}{} }
func (a *countingStopAction) Describe() action_kit_api.ActionDescription {
	return action_kit_api.ActionDescription{Id: "test.counting-stop", Kind: action_kit_api.Attack, TimeControl: action_kit_api.TimeControlExternal}
}
func (a *countingStopAction) Prepare(context.Context, *struct{}, action_kit_api.PrepareActionRequestBody) (*action_kit_api.PrepareResult, error) {
	return nil, nil
}
func (a *countingStopAction) Start(context.Context, *struct{}) (*action_kit_api.StartResult, error) {
	return nil, nil
}
func (a *countingStopAction) Stop(context.Context, *struct{}) (*action_kit_api.StopResult, error) {
	a.stops++
	if a.stopErr != nil {
		return nil, a.stopErr
	}
	return &action_kit_api.StopResult{Messages: &action_kit_api.Messages{{Message: fmt.Sprintf("stop #%d", a.stops)}}}, nil
}

func sendStop(adapter *actionHttpAdapter[struct{}], executionId uuid.UUID) *httptest.ResponseRecorder {
	body := fmt.Sprintf(`{"executionId": %q, "state": {}}`, executionId)
	rec := httptest.NewRecorder()
	adapter.handleStop(rec, httptest.NewRequest(http.MethodPost, "/stop", nil), []byte(body))
	return rec
}

// The agent retries a stop whose request timed out; the retry must get the first stop's
// result instead of stopping the action again.
func TestHandleStop_repeated_stop_returns_first_result(t *testing.T) {
	action := &countingStopAction{}
	adapter := newActionHttpAdapter[struct{}](action)
	id := uuid.New()

	first := sendStop(adapter, id)
	retry := sendStop(adapter, id)

	assert.Equal(t, 1, action.stops)
	assert.Equal(t, http.StatusOK, retry.Code)
	assert.JSONEq(t, first.Body.String(), retry.Body.String())
	assert.Contains(t, retry.Body.String(), "stop #1")
}

func TestHandleStop_retry_after_failed_stop_stops_again(t *testing.T) {
	action := &countingStopAction{stopErr: errors.New("boom")}
	adapter := newActionHttpAdapter[struct{}](action)
	id := uuid.New()

	assert.Equal(t, http.StatusInternalServerError, sendStop(adapter, id).Code)
	action.stopErr = nil
	assert.Equal(t, http.StatusOK, sendStop(adapter, id).Code)
	assert.Equal(t, 2, action.stops)
}

func TestHandleStop_without_execution_id_always_stops(t *testing.T) {
	action := &countingStopAction{}
	adapter := newActionHttpAdapter[struct{}](action)

	sendStop(adapter, uuid.Nil)
	sendStop(adapter, uuid.Nil)

	assert.Equal(t, 2, action.stops)
}

func (a *countingStopAction) Status(context.Context, *struct{}) (*action_kit_api.StatusResult, error) {
	return &action_kit_api.StatusResult{Completed: false}, nil
}

func TestHandleStatus_after_stop_request_is_not_reported_as_extension_stop(t *testing.T) {
	adapter := newActionHttpAdapter[struct{}](&countingStopAction{})
	id := uuid.New()
	sendStop(adapter, id)

	rec := httptest.NewRecorder()
	adapter.handleStatus(rec, httptest.NewRequest(http.MethodPost, "/status", nil), []byte(fmt.Sprintf(`{"executionId": %q, "state": {}}`, id)))

	assert.JSONEq(t, `{"completed": false, "state": {}}`, rec.Body.String(), "status must still ask the action, not report an extension stop")
}

// Stop requests must not push the extension's own stops (e.g. heartbeat timeout) out of stopEvents.
func TestHandleStop_stop_requests_do_not_evict_extension_stops(t *testing.T) {
	adapter := newActionHttpAdapter[struct{}](&countingStopAction{})
	stoppedByExtension := uuid.New()
	markAsStopped(stoppedByExtension, "heartbeat timeout")

	for range 150 {
		sendStop(adapter, uuid.New())
	}

	assert.NotNil(t, getStopEvent(stoppedByExtension))
}

func TestHandleStop_result_is_forgotten_after_ttl(t *testing.T) {
	defer func(ttl time.Duration) { stopResultTTL = ttl }(stopResultTTL)
	stopResultTTL = 10 * time.Millisecond
	action := &countingStopAction{}
	adapter := newActionHttpAdapter[struct{}](action)
	id, other := uuid.New(), uuid.New()

	sendStop(adapter, id)
	sendStop(adapter, other)
	time.Sleep(20 * time.Millisecond)
	sendStop(adapter, id)

	assert.Equal(t, 3, action.stops, "the expired result must not be returned")
	stopResultsMu.Lock()
	defer stopResultsMu.Unlock()
	assert.NotContains(t, stopResults, other, "expired results must be removed")
}
