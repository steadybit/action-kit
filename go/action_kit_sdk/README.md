# ActionKit Go SDK

This module contains helper and interfaces which will help you to implement actions using
the [action kit go api](https://github.com/steadybit/action-kit/tree/main/go/action_kit_api).

The module encapsulates the following technical aspects:

- JSON marshalling and unmarshalling of action inputs and outputs
- The sdk will wrap around your `describe` call and will provide some meaningful defaults for your endpoint definitions.
- An additional layer of rollback stability. The SDK will keep a copy of your action state in memory to be able to roll back to the previous state in case
  of connections issues.
- Automatic handling of `file` parameters. The SDK will automatically download the file, store it in a temporary directory and delete the file after the action
  has stopped. The `Config`-map in `action_kit_api.PrepareActionRequestBody` will contain the path to the downloaded file.

## Installation

Add the following to your `go.mod` file:

```
go get github.com/steadybit/action-kit/go/action_kit_sdk
```

## Usage

1. Implement at least the `action_kit_sdk.Action` interface:
    - Examples:
        - [go/action_kit_sdk/example_action_test.go](./example_action_test.go)

2. Implement other interfaces if you need them:
    - `action_kit_sdk.ActionWithStatus`
    - `action_kit_sdk.ActionWithStop`
    - `action_kit_sdk.ActionWithMetricQuery`

3. Register your action:
   ```go
   action_kit_sdk.RegisterAction(NewRolloutRestartAction())
   ```

4. Add your registered actions to the index endpoint of your extension:
   ```go
   exthttp.RegisterHttpHandler("/actions", exthttp.GetterAsHandler(action_kit_sdk.GetActionList))
   ```
## Logging what an action does

Use `execlog` for the lines that explain a run: what the action is about to change, what it found, why it failed.
One call writes the line to the extension's log and to the run's execution log, which customers, Steadybuddy and
coding agents connected through MCP read. The SDK adds the lines to the result of Prepare, Start, Status and Stop.

```go
func (a *ScaleAction) Start(ctx context.Context, state *ScaleState) (*action_kit_api.StartResult, error) {
	execlog.Info(ctx, "Scaling deployment %s/%s from %d to %d replicas", state.Namespace, state.Name, state.Current, state.Desired)
	...
}
```

- `Info`, `Warn` and `Error` reach both logs; `Debug` only the extension's log.
- Each call sends at most 20 info lines (`execlog.MaxInfoMessages`); the rest stay in the extension's log, and one line
  says how many were left out. Warnings and errors are always sent. The same line is sent once per call.
- Nothing is kept between calls: in a Status that runs every few seconds, log only when something changed.
- Lines are sent with the result of the call they were logged in. A goroutine that keeps logging with the call's
  `ctx` after the call returned only reaches the extension's log.
- In the run's log, the lines show the time the call returned, in the order they were logged, before the Messages
  the action returns itself. The extension's log keeps the exact time of each line.
- When Stop returns an error, the SDK answers with an error response so that the agent retries the stop. The lines
  are then only in the extension's log.
