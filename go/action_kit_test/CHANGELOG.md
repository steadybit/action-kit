# Changelog

## 1.4.19

- fix: `CreateDeployment` and `WaitForDeploymentPhase` wait until the deployment rolled out all its pods and they
  have the phase, and return the pods in the phase. An empty pod list counted as done, so a deployment whose pods
  weren't created yet returned no pods (flaky `assert.Len(t, nginx.Pods, 2)` in extension-kubernetes).
  `WaitForDeploymentPhase` now needs the name of an existing Deployment, not of another workload

## 1.4.18

- feat: the e2e tests run minikube with containerd by default instead of docker, as most Kubernetes clusters use
  containerd. The e2e coverage report is then `e2e/e2e-coverage-containerd.out`, so extensions relying on the default
  need it in `sonar.go.coverage.reportPaths`; `WithRuntimes(RuntimeDocker)` keeps the previous behaviour
- chore: use `action_kit_api.GetSpec` instead of the deprecated `GetSwagger` (same result; `GetSwagger` now only calls it)
- chore(deps): `action_kit_api` v2.10.5 → v2.11.2, `extension-kit` 1.12.3 → 1.13.2, `k8s.io/api`, `k8s.io/apimachinery` and `k8s.io/client-go` 0.37.2 → 0.37.3

## 1.4.17

- fix: `CollectCoverage(m, e)` adds the extension's coverage so far to the e2e report. Coverage is only collected
  after all test cases ran, from the running extension's in-memory counters, so a test that kills the extension
  process (e.g. `pkill -9`) dropped the coverage of every test before it. Such a test now calls `CollectCoverage`
  right before the kill, and the report merges both runs

## 1.4.16

- chore: the `Netperf` image runs as the unprivileged user `65534` (nobody) instead of root

## 1.4.15

- fix: `Netperf` builds one image (`steadybit/netperf:local`, with both netperf and netserver) from a Dockerfile
  in this module, based on `debian:trixie-slim`, instead of the two upstream `nerdalert/netperf-netserver` images
  based on `ubuntu:latest`. Ubuntu's mirrors were not resolvable from the GitHub runners, so every e2e run with a
  netperf test failed (`E: Unable to locate package netperf`, then `ErrImagePull` for `networkstatic/netserver:local`)

## 1.4.14

- fix: `Iperf` package loss measurements are less flaky under network attacks
  - `MeasurePackageLoss` sends at 10 Mbit/s instead of iperf's default 1 Mbit/s. A reading now has ~2,400 instead
    of ~250 datagrams, so at 10% loss it scatters by ~0.6 instead of ~2 points and no longer falls outside the
    expected range by chance
  - `MeasurePackageLoss` stops an iperf run after 8s. Under the attack a run now and then hung until the attack
    ended, and all following measurements then saw no loss
  - `AssertPackageLoss` no longer counts a failed iperf run as a measurement of 0% loss
  - `AssertPackageLossWithRetry` retries failed iperf runs (e.g. "unable to read from stream socket") instead of
    giving up on the first one, and waits 500ms between measurements

## 1.4.13

- fix: e2e coverage is merged across all `WithMinikube` runs of a test binary. Each run used to overwrite
  `e2e-coverage-<runtime>.out`, so with several runs (one minikube per configuration) only the last one reached
  Sonar, and coverage that the main suite had produced was dropped. The raw data of each run is now kept in a
  temp directory outside the repository and the report is regenerated from all of them
- fix: `Extension.Reconfigure` (and `ResetConfig`) works for extensions deployed as a Deployment. After the helm
  upgrade it used to wait for the previous revision's pod, which was terminating and never became ready again; it
  now waits until the pods that are not being deleted are all ready and the same set was seen on two consecutive
  polls
- chore(deps): `github.com/steadybit/extension-kit` 1.11.2 → 1.12.1, `github.com/getkin/kin-openapi` 0.149.0 →
  0.151.0, `k8s.io/api`, `k8s.io/apimachinery`, `k8s.io/client-go` 0.37.0 → 0.37.1, `golang.org/x/sync` 0.23.0 →
  0.24.0, `golang.org/x/text` 0.42.0 → 0.43.0

## 1.4.12

- fix: give the nginx fixtures a 5s termination grace period — `kubectl delete pod` blocks until the pod is
  really gone, and these pods intermittently ignore their stop signal and are only force-killed at the 30s
  default deadline, stalling any e2e test that deletes a pod and then asserts on what follows

## 1.4.11

- fix: report why a poll timed out instead of rendering `last error: %!w(<nil>)` — `PollForTarget` and
  `PollForEnrichmentData` now distinguish a failing discovery from one that returned results none of which
  matched the predicate, and name the target id; `WaitForContainerStatusUsingContainerEngine` reports the
  last observed status
- Update dependencies (notably k8s.io/client-go 0.36.4 → 0.37.0 and extension-kit 1.10.4 → 1.11.2)

## 1.4.10

- expose an action's artifacts to e2e tests via `ActionExecution.Artifacts()`
- Update dependencies

## 1.4.9

- fix: avoid a client-go certificate rotation data race in the minikube client

## 1.4.8

- Update dependencies (including letting the Go patch version float instead of pinning it)

## 1.4.7

- add duration measurement to action execution via `ActionExecution.Duration()`
- Update dependencies

## 1.4.6

- fix: shutdown minikube after e2e tests

## 1.4.5

- wait for dns to be ready before running tests
- Update dependencies

## 1.4.4

- Update dependencies

## 1.4.3

## 1.4.2

- support for creating config maps in e2e tests

## 1.4.1

- support for creating ingress resources in e2e tests

## 1.4.0

- Update dependencies (golang 1.24)

## 1.3.2

- Update dependencies

## 1.3.1

- Add options to reconfigure the extension without restarting minikube

## 1.3.0

- Update to golang 1.23

## 1.2.16

- Fix: tail of extension log aborted on huge lines

## 1.2.15

- Add endpoint validation helper

## 1.2.14

- Fix: Nil pointer deref

## 1.2.12

- Fix: Workaround for build images on containerd not working via minikube

## 1.2.11

- Workaround for build images on containerd not working via minikube

## 1.2.10

- Build images for iperf3/netperf on minikube instead of pulling

## 1.2.9

- Option to specify image tag in e2e tests

## 1.2.8

- Collect messages from actions

## 1.2.7

- Fix: action client not taking errors from start into account

## 1.2.6

- Wait for extension to be ready before the portforwarding

## 1.2.5

- WaitForDeploymentPhase checks all pods for reaching the wanted phase

## 1.2.4

- wait on coredns to be ready before running tests

## 1.2.3

- fix livelock introduced in 1.2.2

## 1.2.2

- don't limit extension log to 10s

## 1.2.1

- fix data race

## 1.2.0

- Add schema validation to action endpoints

## 1.1.1

- reference image name using full repository reference

## 1.1.0

- refactor hooks in WithMinikube
- refactor to use the test discovery client

## 1.0.15

- fix: ActionExecution.Cancel may hang if action failed in preparation

## 1.0.14

- don't swallow errors from action cancel

## 1.0.13

- added support for `enrichmentData` in discoveries

## 1.0.12

## 1.0.11

- added function to get metrics of status calls

## 1.0.9

- Update to action-kit api 2.7.0

## 1.0.8

- add method iperf testing
- 
## 1.0.7

- get logs of failing pods during startup (don't use `--wait` for `helm install`, instead poll pods and grab logs manually)

## 1.0.6

- add e2e before and after hooks

## 1.0.5

- export method for executing ssh command
- incorrect handling of failure from status

## 1.0.4

- convert coverage data to support sonarqube

## 1.0.3

- try to download coverage data from extensions after e2e tests

## 1.0.2

- fix: AssertLogContains produces endless loop if timeout reached
- added AssertLogContainsWithTimeout

## 1.0.1

- print response body on error

## 1.0.0

- Initial release

