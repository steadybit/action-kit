# Changelog

## Unreleased

- fix: lines logged with `execlog` keep their order in the run's log. They no longer carry the extension's timestamp, which the agent could shift by up to a second; the agent stamps them when it receives them.

## 1.5.0

- feat: `execlog` writes an action's log line to the extension's log and to the run's execution log in one call, e.g. `execlog.Info(ctx, "Scaling deployment %s from %d to %d replicas", name, 3, 0)`. The SDK adds the lines to the result of Prepare, Start, Status and Stop. Each call sends at most 20 info lines; warnings and errors are always sent.
- fix: the OS information Message is sent once per run instead of once per target, as long as the agent passes the run's id
- fix: `RegisterCoverageEndpoints` registers `/coverage/meta` and `/coverage/counters` only in a binary built with `-cover`. Before, every extension served them, and an uninstrumented one answered with an empty body.
- fix: the error title "Modify the state through the given state pointer" states the next step without "please"
- chore(deps): `extension-kit` 1.13.4 → 1.13.7, `klauspost/compress` 1.20.5 → 1.21.0, `golang.org/x/sys` 0.50.0 → 0.51.0

## 1.4.4

- fix: the SDK's own error titles ("Failed to start action", "Failed to parse request body" and so on) no longer end with a full stop, like other titles. See the [wording guide](https://github.com/steadybit/extension-kit/blob/main/docs/wording.md#punctuation).
- fix: "Too many file headers for parameter <name>" instead of "Fileheaders", and "Action was stopped by extension: <reason>" has its colon on the stop path too.

## 1.4.3

- fix: an error an action returns keeps the title the extension chose in Prepare, Start, Status, Stop and QueryMetrics, however it was returned: as a value (what `extension_kit.ToError` returns), as a pointer, or wrapped with `%w`. Before, Prepare, Start and Status only recognised a pointer and Stop and QueryMetrics only a value, so the others reached the user as "Failed to start action." (or similar) with the real title buried in the detail. Stop and QueryMetrics still answer with an HTTP error response, so the agent keeps retrying a failed stop.
- chore(deps): `extension-kit` 1.12.3 → 1.13.2, `klauspost/compress` 1.20.3 → 1.20.5, `golang.org/x/sys` 0.49.0 → 0.50.0

## 1.4.2

- fix: a repeated stop for the same execution returns the first stop's result instead of stopping again
- chore(deps): update dependencies

## 1.3.2

- fix: prevent data races and panics in the action stop/heartbeat handling — guard the shared `stopEvents` slice with a mutex, make `heartbeat.Monitor.Stop` idempotent, and make `RecordHeartbeat` a non-blocking, closed-safe send, so concurrent stop/status/timeout paths can no longer crash the extension (double-close / send-on-closed-channel / slice race)
- fix: stop and replace an existing heartbeat monitor when an action is started again for the same execution id, instead of leaking the previous monitor's goroutines
- refactor: use the shared `extheartbeat` watchdog from extension-kit instead of the local `heartbeat` package (removed); requires extension-kit v1.10.7

## 1.3.1

- Update dependencies

## 1.3.0

- Fixed state handling bug: 
  - when 
    - an action was returning an error directly (not as part of the `*Result` types)
    - from the `prepare`, `start` and `status` methods
    - and the action had modified the state before
  - then
    - the modified state was not passed to the `stop` method
- Update dependencies

## 1.2.0

- Update dependencies (golang 1.24)

## 1.1.14

- improve heartbeat handling
- support signal handler provided by extension-kit / deprecated own signal handler
- update dependencies

## 1.1.13

## 1.1.12

- fix error handling in actionHttpAdapter.handlePrepare

## 1.1.11

- prevent extension heartbeat processing from stopping randomly

## 1.1.10

- add possibility to pass callback functions to InstallSignalHandler
- update deps

## 1.1.9

- update extension-kit

## 1.1.8

- Use 5s as minimum interval for expected heartbeats

## 1.1.7

- Added `ClearRegisteredActions` for testing purposes

## 1.1.6

- Update to action-kit api 2.7.2

## 1.1.5

- Update to action-kit api 2.7.0

## 1.1.4

- report extension shutdown as error and not as failure

## 1.1.3

- Added endpoints to fetch coverage results

## 1.1.2
 
- Fix Status-Endpoint registration and check for Status-Endpoint if TimeControl "Internal" is used

## 1.1.1

- Handle `file` parameters: Download files from the platform, store them in a temporary directory and pass the path to the action in the PrepareActionRequest.

## 1.1.0

- QueryMetricsRequestBody was missing in QueryMetrics-interface

## 1.0.2

- Add signal handler that stops active actions on SIGTERM, SIGINT and SIGUSR1
- Augment ActionWithStop with a status endpoint. To report stops by the extension.
- When status requests are missing 4 times in a row we consider the connection to the agent as broken and stop active actions.

## 1.0.1

- Log heartbeat request on debug level
- Fix bug in heartbeat and signal handling


## 1.0.0

- Initial release

