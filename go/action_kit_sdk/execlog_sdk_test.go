// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 Steadybit GmbH

package action_kit_sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/uuid"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
	"github.com/steadybit/action-kit/go/action_kit_sdk/execlog"
	"github.com/steadybit/extension-kit/extruntime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// loggingAction logs a line with execlog in every call and returns a Message of its own in Prepare.
type loggingAction struct {
	statusErr error
}

func (a *loggingAction) NewEmptyState() struct{} { return struct{}{} }
func (a *loggingAction) Describe() action_kit_api.ActionDescription {
	return action_kit_api.ActionDescription{Id: "test.logging", Kind: action_kit_api.Attack, TimeControl: action_kit_api.TimeControlExternal}
}
func (a *loggingAction) Prepare(ctx context.Context, _ *struct{}, _ action_kit_api.PrepareActionRequestBody) (*action_kit_api.PrepareResult, error) {
	execlog.Info(ctx, "prepare line")
	return &action_kit_api.PrepareResult{Messages: &action_kit_api.Messages{{Message: "returned by prepare"}}}, nil
}
func (a *loggingAction) Start(ctx context.Context, _ *struct{}) (*action_kit_api.StartResult, error) {
	execlog.Info(ctx, "start line")
	return nil, nil
}
func (a *loggingAction) Status(ctx context.Context, _ *struct{}) (*action_kit_api.StatusResult, error) {
	execlog.Warn(ctx, "status line")
	return nil, a.statusErr
}
func (a *loggingAction) Stop(ctx context.Context, _ *struct{}) (*action_kit_api.StopResult, error) {
	execlog.Info(ctx, "stop line")
	return nil, nil
}

func messageTexts(t *testing.T, rec *httptest.ResponseRecorder) []string {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	var result struct {
		Messages *action_kit_api.Messages `json:"messages"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
	var texts []string
	if result.Messages != nil {
		for _, m := range *result.Messages {
			texts = append(texts, m.Message)
		}
	}
	return texts
}

func sendPrepare(adapter *actionHttpAdapter[struct{}], executionContext string) *httptest.ResponseRecorder {
	body := fmt.Sprintf(`{"executionId": %q, "config": {}%s}`, uuid.New(), executionContext)
	rec := httptest.NewRecorder()
	adapter.handlePrepare(rec, httptest.NewRequest(http.MethodPost, "/prepare", nil), []byte(body))
	return rec
}

func send(handler func(http.ResponseWriter, *http.Request, []byte)) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler(rec, httptest.NewRequest(http.MethodPost, "/", nil), []byte(fmt.Sprintf(`{"executionId": %q, "state": {}}`, uuid.New())))
	return rec
}

func TestExeclog_lines_are_added_to_every_result(t *testing.T) {
	adapter := newActionHttpAdapter[struct{}](&loggingAction{})

	prepared := messageTexts(t, sendPrepare(adapter, ""))
	require.GreaterOrEqual(t, len(prepared), 2)
	assert.Equal(t, []string{"prepare line", "returned by prepare"}, prepared[:2], "logged lines come before the returned Messages")
	assert.Equal(t, []string{"start line"}, messageTexts(t, send(adapter.handleStart)))
	assert.Equal(t, []string{"status line"}, messageTexts(t, send(adapter.handleStatus)))
	assert.Equal(t, []string{"stop line"}, messageTexts(t, send(adapter.handleStop)))
}

func TestExeclog_lines_are_kept_when_status_returns_an_error(t *testing.T) {
	adapter := newActionHttpAdapter[struct{}](&loggingAction{statusErr: errors.New("boom")})
	rec := send(adapter.handleStatus)
	assert.Equal(t, []string{"status line"}, messageTexts(t, rec))
	assert.Contains(t, rec.Body.String(), "boom")
}

func TestOS_information_is_sent_once_per_run(t *testing.T) {
	osInfo := extruntime.GetUnameInformation()
	if osInfo == "" {
		t.Skip("no OS information on this platform")
	}
	adapter := newActionHttpAdapter[struct{}](&loggingAction{})
	run := rand.IntN(1_000_000_000)
	inRun := func(run int) string { return fmt.Sprintf(`, "executionContext": {"executionId": %d}`, run) }

	assert.Contains(t, messageTexts(t, sendPrepare(adapter, inRun(run))), osInfo, "first target of the run")
	assert.NotContains(t, messageTexts(t, sendPrepare(adapter, inRun(run))), osInfo, "second target of the same run")
	assert.Contains(t, messageTexts(t, sendPrepare(adapter, inRun(run+1))), osInfo, "another run")
	assert.Contains(t, messageTexts(t, sendPrepare(adapter, "")), osInfo, "without the run's id, as before")
	assert.Contains(t, messageTexts(t, sendPrepare(adapter, "")), osInfo, "without the run's id, every time")
}

func TestRecentRuns_forgets_the_oldest_run(t *testing.T) {
	runs := recentRuns{limit: 2}
	assert.True(t, runs.add(1))
	assert.False(t, runs.add(1))
	assert.True(t, runs.add(2))
	assert.True(t, runs.add(3), "forgets run 1")
	assert.True(t, runs.add(1), "run 1 was forgotten")
	assert.False(t, runs.add(3))
}
