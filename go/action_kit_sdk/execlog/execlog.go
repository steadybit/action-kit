// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2026 Steadybit GmbH

// Package execlog writes an action's log lines to the two places they belong: the extension's own log (the pod log)
// and the run's execution log, which customers, Steadybuddy and coding agents connected through MCP read.
//
// Call Info, Warn or Error with the context the SDK passes to Prepare, Start, Status and Stop. The SDK adds the lines
// to the call's result as Messages, so the action does not have to. Without that context, for example in a discovery,
// a line only goes to the extension's log.
//
//	execlog.Info(ctx, "Scaling deployment %s/%s from %d to %d replicas", namespace, name, current, desired)
//
// Each call sends at most MaxInfoMessages info lines; the rest only go to the extension's log, and one line says how
// many were left out. Warnings and errors are always sent. A line sent again with the same level and text in the same
// call is sent once. Nothing is kept between calls: a Status that runs every few seconds should only log when
// something changed.
package execlog

import (
	"context"
	"fmt"
	"sync"

	"github.com/google/uuid"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"
	"github.com/steadybit/action-kit/go/action_kit_api/v2"
)

// MaxInfoMessages is the number of info lines one call of Prepare, Start, Status or Stop sends to the execution log.
// Steadybuddy reads a limited number of lines per run, shared by all targets and steps, so a busy action would
// otherwise push the lines that explain the run out of its view.
const MaxInfoMessages = 20

type ctxKey struct{}

type collector struct {
	executionId uuid.UUID
	actionId    string

	mu       sync.Mutex
	messages action_kit_api.Messages
	sent     map[string]struct{}
	infos    int
	omitted  int
}

// WithCollector returns a context whose log lines are collected as Messages. The SDK calls it before it calls an
// action and adds the collected Messages to the result with Collected. Extensions don't need to call it.
func WithCollector(ctx context.Context, executionId uuid.UUID, actionId string) context.Context {
	return context.WithValue(ctx, ctxKey{}, &collector{executionId: executionId, actionId: actionId, sent: map[string]struct{}{}})
}

// Collected returns the Messages logged with ctx since the last call of Collected, and a last line saying how many
// info lines were only written to the extension's log. It returns nil for a context without a collector.
func Collected(ctx context.Context) action_kit_api.Messages {
	c, _ := ctx.Value(ctxKey{}).(*collector)
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	messages := c.messages
	if c.omitted > 0 {
		text := fmt.Sprintf("%d more lines are only in the extension's log", c.omitted)
		if c.omitted == 1 {
			text = "1 more line is only in the extension's log"
		}
		messages = append(messages, message(action_kit_api.Info, text))
	}
	c.messages, c.sent, c.infos, c.omitted = nil, map[string]struct{}{}, 0, 0
	return messages
}

// Debug writes a line to the extension's log only: the agent doesn't forward debug Messages to the execution log.
func Debug(ctx context.Context, format string, args ...any) {
	write(ctx, zerolog.DebugLevel, format, args)
}

// Info writes a line to the extension's log and the execution log, e.g. what the action is about to change.
func Info(ctx context.Context, format string, args ...any) {
	write(ctx, zerolog.InfoLevel, format, args)
}

// Warn writes a warning to the extension's log and the execution log. Warnings are never left out.
func Warn(ctx context.Context, format string, args ...any) {
	write(ctx, zerolog.WarnLevel, format, args)
}

// Error writes an error to the extension's log and the execution log. Errors are never left out. It doesn't fail the
// step: return an error from the action for that.
func Error(ctx context.Context, format string, args ...any) {
	write(ctx, zerolog.ErrorLevel, format, args)
}

func write(ctx context.Context, level zerolog.Level, format string, args []any) {
	text := format
	if len(args) > 0 {
		text = fmt.Sprintf(format, args...)
	}
	c, _ := ctx.Value(ctxKey{}).(*collector)

	event := log.WithLevel(level)
	if c != nil {
		event = event.Str("actionId", c.actionId).Str("executionId", c.executionId.String())
	}
	event.Msg(text)

	if c == nil || level == zerolog.DebugLevel {
		return
	}
	c.add(messageLevel(level), text)
}

func (c *collector) add(level action_kit_api.MessageLevel, text string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := string(level) + "\x00" + text
	if _, ok := c.sent[key]; ok {
		return
	}
	if level == action_kit_api.Info {
		if c.infos >= MaxInfoMessages {
			c.omitted++
			return
		}
		c.infos++
	}
	c.sent[key] = struct{}{}
	c.messages = append(c.messages, message(level, text))
}

func messageLevel(level zerolog.Level) action_kit_api.MessageLevel {
	switch level {
	case zerolog.WarnLevel:
		return action_kit_api.Warn
	case zerolog.ErrorLevel:
		return action_kit_api.Error
	default:
		return action_kit_api.Info
	}
}

// message leaves Timestamp empty on purpose: the agent then stamps the line with the time it received the response,
// in the order of the list. A timestamp set here would be shifted by an offset the agent derives from the response's
// Date header, which only has whole seconds, and the line could land up to a second after lines logged later.
func message(level action_kit_api.MessageLevel, text string) action_kit_api.Message {
	return action_kit_api.Message{Level: &level, Message: text}
}
