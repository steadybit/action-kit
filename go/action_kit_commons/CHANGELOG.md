# Changelog

## Unreleased

- fix: the deprecation warnings for the `STEADYBIT_EXTENSION_RUNC_*` environment variables state the replacement without "please"

## 1.16.5

- fix: texts quote values and labels with double quotes instead of single quotes
- fix: the kernel configuration error states the next step without "please"

## 1.16.4

- fix(dnsresolve): hostnames that are a CNAME resolve to the addresses at the end of the alias chain. Before, `dig` answers listing the addresses under the alias target were not attributed to the requested hostname, so network attacks failed with "could not resolve hostnames". A dangling CNAME or a CNAME loop still fails. Thanks to @jay-hankins (#577).

## 1.16.3

- fix(netfault): `PreflightCheck` refuses an attack that needs more tc commands than an interface supports, e.g. because of a long list of single excluded ports. Before, the attack started without any effect and its Stop then failed with "Failed to revert network settings". The error now names the commands needed per interface, the limit (which counts the automatic excludes for the agent and extensions too), and to narrow the attack or use port ranges or CIDRs. Reverting such an attack succeeds without running anything, as it was never applied.
- fix(network): `NetWithPortRange.Contains` also compares the prefix lengths. Before, a network contained every network whose address it held, so condensing many excludes could replace a larger exclude (e.g. a user's `10.0.0.0/8`) with a smaller merged one (`10.0.0.0/23`), and the attack then hit traffic that should have been spared.
- fix(network): `ParsePortRange` accepts port 65535. `1-65535` parses as `PortRangeAny`, like `*`, so it also matches portless protocols such as ICMP.
- fix(network): `PortRange.IsNeighbor` no longer wraps at port 65535.
- fix(netfault): the TCP reset writes any port as `1:65535` instead of `1:65534`, so an exclude on any port also protects port 65535.

## 1.16.2

- fix(netfault): reverting a network attack can be retried safely
- fix(netfault): apply and revert each iptables table separately, so one failing table doesn't skip the others

## 1.16.1

- fix(diskfill): the fill file is unlinked right after it is opened and held open by a holder process until the attack ends, so the filled space is freed even if the extension is terminated during the attack. The holder ends after `Opts.Duration` (also while the fill still runs), on `Stop`, or when the extension dies; `Stop` no longer removes a file. The file shows up in `df`, but not in `ls` or `du`; extensions can show `UnlinkedFileMessage` to tell users. `Opts.Args` no longer takes a path override.
- chore(deps): bump `golang.org/x/sys` to v0.50.0 and `golang.org/x/sync` to v0.25.0

## 1.16.0

- feat(proxyfault): decode the proxy's per-request counters. `Snapshot` and `HostStat` gain `RequestsMatched` and `RequestsFaulted` (`requests_matched` / `requests_faulted`, globally and per host), so extensions can show the share of faulted requests now that transparent-proxy rolls the fault per request on cleartext HTTP. Older proxies report zero.
- feat(proxyfault): let the proxy verify dependencies with the extension's custom CA. The paths in `SSL_CERT_DIR` / `SSL_CERT_FILE` that exist are bind-mounted read-only into the sidecar at the same place, so forwarded HTTPS requests trust the same CAs as the extension. `Opts.UpstreamInsecureSkipVerify` passes `--upstream-insecure-skip-verify`, for extensions to set from `STEADYBIT_EXTENSION_INSECURE_SKIP_VERIFY`.

## 1.15.0

- feat(proxyfault): opt in to intercepting loopback traffic. `InterceptLoopback` passes `--intercept-loopback` to the transparent proxy, which otherwise leaves loopback alone; `LoopbackExcludePorts` keeps the extension's own ports out when the target shares the host network. Both are part of the shared interception args, so `--revert` rebuilds the same filter.
- chore(deps): bump `github.com/moby/sys/capability` to v0.5.0

## 1.14.2

- fix(netfault): a TCP reset with mixed IPv4/IPv6 includes was not reverted. The filter of the attack registered as active was sorted in place after the registration, so the opts decoded on stop no longer matched it: the revert was skipped as "rejected at start", leaving the iptables rules on the host, and the attack stayed registered, rejecting every following network attack in that network namespace.
- fix(netfault): `Revert` checks whether the network namespace still exists. If it is gone, the attack is only dropped from the active ones; previously callers skipped the revert and left it registered, so a later namespace reusing the id rejected its first attack.
- fix(netfault): `CondenseNetWithPortRange` sorted the caller's slice instead of its copy.
- fix(ociruntime): `NamespacesExists` only reports a namespace as gone when `stat` reports a missing file (in the C locale); any other `nsenter`/`stat` failure is returned as an error.
- fix(diskfill): `df` and `rm` run in the C locale. With a host installation on a non-English system fill disk failed with `failed to parse 1k-blocks of df output`.

## 1.14.1

- fix(netfault): skip the revert of an attack that was rejected at start because it conflicts with an attack already running in the same network namespace. Previously the agent's stop still ran the delete commands, which match rules by selector and therefore removed the running attack's rules (e.g. a second identical Block Localhost attack disabled the first one; a rejected delay deleted the running attack's root qdisc). After an extension restart nothing is active, so regular reverts still run. Replaces the BlockLocalhost-specific `pref 0` guard.
- chore(deps): bump `golang.org/x/sys` to v0.49.0 and `golang.org/x/sync` to v0.24.0

## 1.14.0

- feat(netfault): add `BlackholeOpts.BlockLocalhost` to also blackhole loopback traffic. The kernel's default `pref 0 lookup local` rule resolves loopback traffic before any blackhole rule is evaluated; when enabled, it is replaced for the attack's duration by a `not to <loopback> lookup local` rule above and a `to <loopback> lookup local` rule below the blackhole rules, so only matching loopback traffic is blocked and non-loopback traffic is resolved exactly as before. Revert re-adds the default rule only when it is missing. The preflight refuses the option when the default `pref 0` rule is absent.
- chore(deps): bump `golang.org/x/sys` and `golang.org/x/sync`

## 1.13.0

- feat(proxyfault): add `Opts.TLSInterceptCA`, a customer-supplied CA that lets an `HTTPStatus` fault also apply to HTTPS dependencies, not just cleartext HTTP. The proxy terminates the matched TLS connection with a certificate minted for its SNI and synthesizes the response. `nil` (the default) leaves HTTPS untouched. The CA is passed on the proxy's stdin, so the key never reaches `argv` or disk.

  **Requires transparent-proxy >= v1.1.0** — older binaries reject `--tls-ca-stdin`. Bump `TRANSPARENT_PROXY_VERSION` in the same change.

- feat(proxyfault): `Snapshot` gains `tls_intercept_rejected` — HTTPS connections whose client refused the minted certificate, i.e. the CA is not in the target's truststore. Not counted as faulted, so a failed interception is visible rather than silent.

## 1.12.0

- feat(proxyfault): add `network/proxyfault`, which launches and manages the steadybit `transparent-proxy` binary inside a target's network namespace (runc sidecar or `ip netns exec`), mirroring `dnsinject`. The proxy self-manages its iptables interception and injects network faults (latency, connection reset, HTTP status) against a target's dependencies; `Revert` provides idempotent out-of-band teardown for the case where the proxy was killed before its own cleanup ran. The proxy is run as an external binary (located via `STEADYBIT_EXTENSION_TRANSPARENT_PROXY_PATH`), so this package has no build dependency on the transparent-proxy module.
- feat(nsrunner): add `network/nsrunner`, a general-purpose exported runner that executes a one-shot command inside a target's network namespace (runc sidecar joined to the target netns, or `ip netns exec` for named namespaces, or the extension's own netns via the process runner). It mirrors the netfault runner but is exported and dependency-free, so extensions can run an arbitrary tool or binary in a discovered container/host netns — feeding stdin as a batch of directives and reading back combined output. Used by the upcoming transparent-proxy network-fault extension to apply iptables interception rules in the target namespace.

## 1.11.0

- feat(memfill): let memfill join the target's memory cgroup and PID namespace itself, instead of wrapping it in `cgexec -g memory:<path>` and a second `nsenter -t <pid> -p -F`. The fill process is now launched as `nsenter -t 1 -C -- memfill --target-cgroup-path <path> --target-pid <pid> ...`; the outer `nsenter` (host cgroup namespace) is unchanged. This removes the `libcgroup-tools` runtime dependency, which has no Enterprise Linux 9 package and never supported cgroup v2, so consumers can drop `cgroup-tools` / `/usr/bin/cgexec` from their packaging.

  **Requires memfill >= v1.5.0** — older binaries reject the new flags. Bump `MEMFILL_VERSION` in the same change.

## 1.10.5

- fix(netfault): report repeated `tc` batch errors only once. `tc -batch` emits one error per failed batch line, so actions installing many rules (e.g. network delay) rendered the same message dozens of times in the user-facing error details. Identical messages are now deduplicated when rendering, keeping the first occurrence with an `(and N more)` suffix; the structured error list and ignore-filtering are unchanged.

## 1.10.4

- fix(netfault): network attacks now affect portless protocols such as ICMP. When no port was configured, the generated rules still carried a dport/sport selector for the any-port wildcard, restricting matching to port-bearing protocols (TCP/UDP/SCTP) and letting ICMP traffic escape e.g. the blackhole. The port selector is now omitted for the any-port wildcard.

## 1.10.3

- feat(memfill): pass `--reserve`, `--adaptive` and `--oom-score-adj` flags to memfill (requires memfill >= 1.4.0). Callers (e.g. extension-host's host memory fill) can leave a headroom reserve, enable PSI-based adaptive back-off, and set the fill process's `oom_score_adj` — so a host fill can run hard without taking the node NotReady.

## 1.10.2

- fix(netfault): skip restoring children of an anonymous root qdisc during snapshot restore. On stock multi-queue NICs (e.g. AWS ENA `ens5`) the kernel attaches `mq 0:` with one `fq_codel 0: parent :N` per TX queue — all handle 0 and therefore unaddressable via RTNETLINK, so `Qdisc().Replace()` failed with ENOENT (`netlink receive: no such file or directory`) and the Stop of every network attack on such hosts reported "Failed to revert network settings" even though the network was reverted correctly. Skipping is lossless: the kernel re-attaches the identical default tree after `tc qdisc del root`.

## 1.10.1

- fix: guard runtime crash paths — no nil-deref reading a process exit code when a runtime binary fails to start, no index panic parsing empty runtime output (`ociruntime`), no divide-by-zero when a netfault attack has no interfaces, and no nil-deref when a stress/memfill/diskfill process wrapper's `Exited`/`Stop` is called without a successful `Start`
- fix: reject newline injection into `tc`/`iptables` batch stdin and into `dig` stdin, so an unsanitized interface name / rate / hostname forwarded from user input can no longer inject an extra privileged command; also capture the process pid before the SIGTERM timer goroutine to avoid a data race, and skip un-parseable IPs in DNS resolution

## 1.10.0

- **Breaking:** netfault snapshot now lives in caller-owned state, not a process-local map.
  `netfault.Apply` returns `(QdiscSnapshot, error)`; `netfault.Revert` takes the snapshot as a
  fourth argument. Types `QdiscSnapshot` and `InterfaceSnapshot` are exported and JSON-serializable
  so callers can persist them in their action's per-execution state. The in-memory `snapshotStore`
  is removed. This makes the snapshot survive extension restarts mid-attack (state lives on the
  Steadybit platform, not the extension pod) and removes the cross-attack store coordination that
  was already redundant given `activeNetfault` serializes attacks per netns. `tc.Object` JSON
  roundtrip is verified by a new regression test (`TestQdiscSnapshotJSONRoundtrip`) covering mq,
  tuned fq (BucketsLog/Horizon), prio, htb, clsact, ingress, pfifo_fast, noqueue, and filters.

## 1.9.0

- **Breaking:** `netfault.SetSnapshotRestore` is removed. The snapshot/restore path now runs whenever strict mode is OFF (i.e. `SetStrictRootQdisc(false)`), and is implicitly disabled when strict mode is ON because preflight already refuses non-`noqueue` roots. Callers should drop their `SetSnapshotRestore(...)` call; the behaviour is now driven entirely by `SetStrictRootQdisc`.

## 1.8.2

- netfault: opt-in qdisc snapshot/restore. With `SetSnapshotRestore(true)` (env var `STEADYBIT_EXTENSION_NETWORK_SNAPSHOT_RESTORE=true`), Apply captures the root qdisc tree (qdiscs + filters, incl. tuned `fq` params) of every target interface via RTNETLINK and Revert replays it after the attack's `tc del`. Preserves cloud-tuned roots (e.g. GKE's `mq + fq` with `buckets=32768 horizon=2s`) that previously reset to kernel defaults and degraded the host until reboot. Off by default; Linux only.
- netfault snapshot/restore: claim each saved auto-managed root handle via raw RTNETLINK before re-applying children (the kernel hides the auto-attached mq/clsact/ingress handle, so saved Parent refs would otherwise fail with ENOENT); re-anchor child Parents onto the live root as a defensive fallback; strip Stats/XStats/Stats2 from objects before Replace (go-tc rejects them); topological-sort qdiscs parent-first for N-level trees; classify `noqueue`/`pfifo_fast` as kernel-auto-managed.
- netfault snapshot/restore: lifecycle correctness — drop the snapshot if Apply errors, retain it on Revert failure (for retry), Filter().Replace() instead of Add() so leftover attack filters get overwritten, fail-fast on filter-read errors instead of storing partial snapshots.
- netfault snapshot/restore: debug-friendly logging. Apply logs the captured snapshot at INFO in `tc qdisc show`-style format; Revert re-snapshots after restore and logs INFO when state matches, WARN with a diff when it doesn't.

## 1.8.1

- stress: fix `ReadCpusAllowedCount` to count CPUs across all words of the
  `Cpus_allowed` mask. On hosts with more than 32 CPUs the kernel prints the
  mask as comma-separated 32-bit hex words, so the previous single-word parse
  capped the detected CPU count at 32 (causing stress-cpu with "all cores" to
  use only 32 workers).

## 1.8.0

- netfault: use `tc qdisc replace` (instead of `add`) for the root qdisc in
  delay/loss/corruption/bandwidth attacks so they no longer fail on hosts
  with a pre-existing root qdisc (e.g. `mq` on GKE COS / EKS / AKS).
- netfault: add preflight check that warns when an interface has a
  user-installed root qdisc (anything other than `mq`, `noqueue`,
  `pfifo_fast`, `fq_codel`, `fq`); the kernel default will be restored
  after revert in that case.
- **Breaking:** `netfault.Apply` now returns `([]string, error)` — the
  string slice contains preflight warnings to surface to the user.
- **Breaking:** The `Opts` interface no longer requires `ipCommands` or
  `tcCommands`. Subsystem behavior is now opt-in via two new optional
  interfaces: `tcCommandProvider` (`tcCommands` + `tcRootQdiscInterfaces`)
  and `ipCommandProvider` (`ipCommands`), mirroring the existing
  `iptablesScriptProvider`. External `Opts` implementations that returned
  `nil, nil` from these methods can simply remove them; external callers
  that consumed those methods need a type assertion first.

## 1.7.0

- Adds Hostnames []string to Opts, forwarded as repeated --hostname args to the
  dns-inject binary (>= v0.2.0). The new HostnameFiltered counter is parsed from
  the metrics JSON so callers can show how many DNS queries were skipped because
  their qname did not match the configured hostnames.

## 1.6.1

- Add UseMangleChain to TcpResetOpts to enable tcp reset on istio

## 1.6.0

- Add dns-inject wrapper
- Add tcp_reset network fault
- Move network faults using tc/ip/iptables to netfault package

## 1.5.15

- Add filldisk helpers to validate target directory

## 1.5.14

- Set OOM score adjustment in disc fill command

## 1.5.13

- Rephrase conflicting network attack message

## 1.5.12

- Add more context when network attack is conflicting with active one

## 1.5.11

- Update dependencies

## 1.5.10

## 1.5.9

- fix: failing to read correct cgroupV1 path when mixed with v2

## 1.5.7

- fix: correctly reference named network namespace in ip netns exec calls

## 1.5.6

 - fix: ensure stable sortet includes/excludes for network attacks

## 1.5.5

- fix: make DNS hostname resoultion lenient towards case changed
- refa: add STEADYBIT_EXTENSION_DIG_TIMEOUT to configure DNS hostname resolution timeout
- chore: add full trace logging for the dig output and extend the error messages

## 1.5.2

- fix: don't use crun on cgroup v1 systems

## 1.5.1

- refa: rename STEADYBIT_EXTENSION_OCIRUNTIME_RUNTIME_PATH to STEADYBIT_EXTENSION_OCIRUNTIME_PATH

## 1.5.0

- refa: rename runc package to ociruntime package
- feat: add support to run steadybit sidecar containers with crun

## 1.4.1

- feat: add option to ignore cgroup to fill memory

## 1.4.0

- feat: support attacks without using runc

## 1.3.2

- fix: propagate extension environment to started runc processes

## 1.3.1

- perf: allow which namespaces to inspect for a process

## 1.3.0

- Update dependencies (golang 1.24)

## 1.2.24

- Remove dependency on lsns

## 1.2.23

- refa: improve error handling in disk fill

## 1.2.22

- fix: use CAP_DAC_OVERRIDE in stress io attacks to ignore file permissions

## 1.2.21

- fix: use CAP_DAC_OVERRIDE in fill disk attacks to ignore file permissions

## 1.2.20

- fix: properly check file not exist errors during namespace lookup

## 1.2.19

- fix: named network namespace lookup with unexpected name format

## 1.2.18

- feat: add utils.ReadCpusAllowedCount

## 1.2.16

- chore: improve log handling in case of "orphaned" named network namespaces

## 1.2.15

- fix: properly rollback network attacks in case an "orphaned" named network namespace are present

## 1.2.14

- feat: make cap_sys_resource optional for resource attacks

## 1.2.13

- feat: add configuration option to change namespace listing method

## 1.2.12

- refa: add network.NoopOpts for testing purposes

## 1.2.11

- fix: executeIpCommands, split stdout and stderr

## 1.2.10

- feat: add helper to detect cilium

## 1.2.9

- fix: Try aggregating huge list of excludes for network attacks to reduce tc rules needed

## 1.2.8

- refa: Fail early if we know, that we generated too many tc commands
- refa: Only use these exclusion rules which are deemed necessary for the includes

## 1.2.7

- refa: use nsenter instead of runc for running fill memory attacks

## 1.2.6

- fix: check ip command family inet6 support

## 1.2.4

- feat: add common code for fill memory attacks

## 1.2.3

- feat: allow comments on include/excludes
- fix: don't use prio priomap defaults

## 1.2.2

- fix: Race condition in network attacks reporting attack for namespace still active, when it isn't

## 1.2.1

- feat: run stress attacks when cgroup fs was mounted with nsdelegate option

## 1.2.0

- Add ParseCIDRs to parse ip Addresses and CIDRs for network attacks.
- Resolve will not accept empty strings or ip addresses anymore.
- IpToNet was renamed to IpsToNets

## 1.1.12

- Check when CGroup2 nsdelegate is used and running containers on other CGroups

## 1.1.10

- Added noop mode for diskfill attack to avoid errors when the disk is already full enough

## 1.1.8

- Added hint if kernel modules are missing for tc

## 1.1.7

- Prevent different network attacks on the same network ns

## 1.1.6

- Workaround for failing lsns

## 1.1.5

- avoid collisions for cgroups used by stress-ng attacks

## 1.1.4

- Don't apply ipv6 rules if kernel module was disabled

## 1.1.3

- Read cgroup path of container using the root cgroup

## 1.1.2

- fix wrong cgroup path for stress

## 1.1.1

- more robust diskusage helper

## 1.1.0

- add runc helper for running containers
- add stress-ng, diskfill and network helpers

## 1.0.9

- update dependencies

## 1.0.8

- fix panic introduced in 1.0.7

## 1.0.7

- ignore failed delete of non-existent rule

## 1.0.6

- Only consider ip addresses of interfaces that are up in GetOwnIPs

## 1.0.5

- Avoid duplicate ip/tc rules when includes or excludes are not unique

## 1.0.4

- Add utilty to resolve hostnames using dig

## 1.0.3

- Error message for `tc` and rate settings below `8bit/s`

## 1.0.2

- Ignore "Cannot find device" tc error on delete

## 1.0.1

- Add utilities for dealing with tc errors

## 1.0.0

- Initial release

