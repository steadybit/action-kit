// Copyright 2025 steadybit GmbH. All rights reserved.
//go:build !windows

package netfault

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/steadybit/action-kit/go/action_kit_commons/network"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestApply_Order_IptablesBeforeTcWhenTcpPshOnly(t *testing.T) {
	// Disable ipv6 for the test to avoid ip6tables invocation
	ipv6Supported = func() bool { return false }
	defer func() { ipv6Supported = defaultIpv6Supported }()

	opts := &DelayOpts{
		Filter:     Filter{Include: []network.NetWithPortRange{mustParseNetWithPortRange("0.0.0.0/0", "*")}},
		Delay:      100 * time.Millisecond,
		Jitter:     10 * time.Millisecond,
		Interfaces: []string{"eth0"},
		TcpPshOnly: true,
	}

	r := &fakeRunner{}
	_, err := Apply(context.Background(), r, opts)
	assert.NoError(t, err)

	iptablesIdx := -1
	tcBatchIdx := -1
	for i, c := range r.calls {
		if len(c.args) > 0 && c.args[0] == "iptables-restore" {
			iptablesIdx = i
		}
		if len(c.args) > 0 && c.args[0] == "tc" && len(c.cmds) > 0 && strings.HasPrefix(c.cmds[0], "qdisc replace") {
			tcBatchIdx = i
		}
	}

	if !(iptablesIdx >= 0 && tcBatchIdx >= 0) {
		t.Fatalf("expected both iptables-restore and tc batch calls, got: %+v", r.calls)
	}
	if !(iptablesIdx < tcBatchIdx) {
		t.Fatalf("expected iptables-restore to run before tc batch: iptablesIdx=%d, tcBatchIdx=%d", iptablesIdx, tcBatchIdx)
	}
}

// TestOptsProviderMatrix locks down which subsystem providers each Opts type
// implements. Generated commands flow through type assertions in
// generateAndRunCommands, so accidentally adding tcCommands to BlackholeOpts
// (or any similar mistake) would silently start hitting a different code
// path without any other test failing.
func TestOptsProviderMatrix(t *testing.T) {
	cases := []struct {
		name        string
		opts        Opts
		hasIp       bool
		hasTc       bool
		hasIptables bool
	}{
		{"BlackholeOpts", &BlackholeOpts{}, true, false, false},
		{"DelayOpts", &DelayOpts{}, false, true, true},
		{"PackageLossOpts", &PackageLossOpts{}, false, true, false},
		{"CorruptPackagesOpts", &CorruptPackagesOpts{}, false, true, false},
		{"LimitBandwidthOpts", &LimitBandwidthOpts{}, false, true, false},
		{"TcpResetOpts", &TcpResetOpts{}, false, false, true},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			_, isIp := tt.opts.(ipCommandProvider)
			_, isTc := tt.opts.(tcCommandProvider)
			_, isIptables := tt.opts.(iptablesScriptProvider)
			assert.Equal(t, tt.hasIp, isIp, "ipCommandProvider")
			assert.Equal(t, tt.hasTc, isTc, "tcCommandProvider")
			assert.Equal(t, tt.hasIptables, isIptables, "iptablesScriptProvider")
		})
	}
}

func TestDelayOpts_IptablesScripts_FilterByFamily(t *testing.T) {
	opts := &DelayOpts{
		Filter: Filter{
			Include: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.0/24", "80-81"),
				mustParseNetWithPortRange("ff02::114/128", "8000-8001"),
			},
			Exclude: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.1/32", "80"),
				// Overlapping IPv6 exclude to ensure it is retained after optimizeFilter
				mustParseNetWithPortRange("ff02::114/128", "8000"),
			},
		},
		TcpPshOnly: true,
	}

	v4, v6, err := opts.iptablesScripts(modeAdd)
	assert.NoError(t, err)
	// v4 script should not contain IPv6 addresses
	assert.NotContains(t, v4, "ff02::")
	assert.Equal(t, v4, []string{
		"*mangle",
		":STEADYBIT_DELAY - [0:0]",
		"-A OUTPUT -j STEADYBIT_DELAY",
		"-A POSTROUTING -j STEADYBIT_DELAY",
		"-A STEADYBIT_DELAY -p tcp --tcp-flags PSH PSH -d 192.168.2.1/32 --dport 80 -j RETURN",
		"-A STEADYBIT_DELAY -p tcp --tcp-flags PSH PSH -s 192.168.2.1/32 --sport 80 -j RETURN",
		"-A STEADYBIT_DELAY -p tcp --tcp-flags PSH PSH -d 192.168.2.0/24 --dport 80:81 -j MARK --set-mark 0x1",
		"-A STEADYBIT_DELAY -p tcp --tcp-flags PSH PSH -s 192.168.2.0/24 --sport 80:81 -j MARK --set-mark 0x1",
		"COMMIT",
	})

	// v6 script should not contain IPv4 addresses
	assert.NotContains(t, v6, "192.168.")
	assert.Equal(t, v6, []string{
		"*mangle",
		":STEADYBIT_DELAY - [0:0]",
		"-A OUTPUT -j STEADYBIT_DELAY",
		"-A POSTROUTING -j STEADYBIT_DELAY",
		"-A STEADYBIT_DELAY -p tcp --tcp-flags PSH PSH -d ff02::114/128 --dport 8000 -j RETURN",
		"-A STEADYBIT_DELAY -p tcp --tcp-flags PSH PSH -s ff02::114/128 --sport 8000 -j RETURN",
		"-A STEADYBIT_DELAY -p tcp --tcp-flags PSH PSH -d ff02::114/128 --dport 8000:8001 -j MARK --set-mark 0x1",
		"-A STEADYBIT_DELAY -p tcp --tcp-flags PSH PSH -s ff02::114/128 --sport 8000:8001 -j MARK --set-mark 0x1",
		"COMMIT",
	})
}

func TestCondenseNetWithPortRange(t *testing.T) {
	tests := []struct {
		name  string
		nwps  []network.NetWithPortRange
		limit int
		want  []network.NetWithPortRange
	}{
		{
			name: "must not condense when limit is higher than the number of elements",
			nwps: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.1/32", "80"),
				mustParseNetWithPortRange("192.168.2.2/32", "80"),
			},
			limit: 3,
			want: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.1/32", "80"),
				mustParseNetWithPortRange("192.168.2.2/32", "80"),
			},
		},
		{
			name: "must not condense ipv6 with ipv4",
			nwps: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.1/32", "80"),
				mustParseNetWithPortRange("fe80::784c:f9ff:fe48:a552/128", "80"),
			},
			limit: 1,
			want: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.1/32", "80"),
				mustParseNetWithPortRange("fe80::784c:f9ff:fe48:a552/128", "80"),
			},
		},
		{
			name: "must not condense different port ranges",
			nwps: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.1/32", "80"),
				mustParseNetWithPortRange("192.168.2.1/32", "90"),
			},
			limit: 1,
			want: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.1/32", "80"),
				mustParseNetWithPortRange("192.168.2.1/32", "90"),
			},
		},
		{
			name: "should condense greatest common prefix",
			nwps: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.1/32", "80-81"),
				mustParseNetWithPortRange("192.168.2.4/32", "80-81"), //should be condensed with next
				mustParseNetWithPortRange("192.168.2.5/32", "80-81"),
				mustParseNetWithPortRange("192.168.2.6/32", "80-8080"), //should not be condensed, different ports
				mustParseNetWithPortRange("192.168.2.10/32", "80-81"),
			},
			limit: 4,
			want: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.1/32", "80-81"),
				mustParseNetWithPortRange("192.168.2.4/31", "80-81"),
				mustParseNetWithPortRange("192.168.2.6/32", "80-8080"),
				mustParseNetWithPortRange("192.168.2.10/32", "80-81"),
			},
		},
		{
			name: "should condense greatest common prefix further",
			nwps: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.1/32", "80-81"),
				mustParseNetWithPortRange("192.168.2.4/32", "80-81"), //should be condensed with next
				mustParseNetWithPortRange("192.168.2.5/32", "80-81"),
				mustParseNetWithPortRange("192.168.2.6/32", "80-8080"), //should not be condensed, different ports
				mustParseNetWithPortRange("192.168.2.10/32", "80-81"),
			},
			limit: 3,
			want: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.0/29", "80-81"),
				mustParseNetWithPortRange("192.168.2.6/32", "80-8080"),
				mustParseNetWithPortRange("192.168.2.10/32", "80-81"),
			},
		},
		{
			name: "should condense greatest common prefix further",
			nwps: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.1/32", "80-81"),
				mustParseNetWithPortRange("192.168.2.4/32", "80-81"), //should be condensed with next
				mustParseNetWithPortRange("192.168.2.5/32", "80-81"),
				mustParseNetWithPortRange("192.168.2.6/32", "80-8080"), //should not be condensed, different ports
				mustParseNetWithPortRange("192.168.2.10/32", "80-81"),
			},
			limit: 2,
			want: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.0/28", "80-81"),
				mustParseNetWithPortRange("192.168.2.6/32", "80-8080"),
			},
		},
		{
			name: "should condense",
			nwps: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.0.0/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.4/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.8/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.12/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.16/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.20/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.24/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.28/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.32/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.36/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.40/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.44/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.48/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.52/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.56/30", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.60/30", "8086-8088"),
			},
			limit: 5,
			want: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.0.0/28", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.16/28", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.32/28", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.48/29", "8086-8088"),
				mustParseNetWithPortRange("192.168.0.56/29", "8086-8088"),
			},
		},
		{
			name: "must condense unsorted input",
			nwps: []network.NetWithPortRange{
				mustParseNetWithPortRange("192.168.2.2/32", "80"),
				mustParseNetWithPortRange("10.0.0.1/32", "80"),
				mustParseNetWithPortRange("192.168.2.1/32", "80"),
			},
			limit: 2,
			want: []network.NetWithPortRange{
				mustParseNetWithPortRange("10.0.0.1/32", "80"),
				mustParseNetWithPortRange("192.168.2.0/30", "80"),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			input := slices.Clone(tt.nwps)
			result := CondenseNetWithPortRange(tt.nwps, tt.limit)
			assert.Equalf(t, toString(tt.want), toString(result), "CondenseNetWithPortRange(%v, %v)", tt.nwps, tt.limit)
			assert.Equal(t, input, tt.nwps, "must not modify its input")
		})
	}
}

func toString(s []network.NetWithPortRange) string {
	slices.SortFunc(s, network.NetWithPortRange.Compare)
	var sb strings.Builder
	for _, portRange := range s {
		sb.WriteString(portRange.String())
		sb.WriteString("\n")
	}
	return sb.String()
}

func TestRevert_OfGoneNamespaceRunsNothing(t *testing.T) {
	ipv6Supported = func() bool { return false }
	defer func() { ipv6Supported = defaultIpv6Supported }()

	ns := "gone"
	opts := &BlackholeOpts{Filter: Filter{Include: []network.NetWithPortRange{mustParseNetWithPortRange("10.0.0.0/8", "*")}}}
	_, err := Apply(context.Background(), &fakeRunner{netNsId: ns}, opts)
	require.NoError(t, err)

	r := &fakeRunner{netNsId: ns, netNsGone: os.ErrNotExist}
	assert.NoError(t, Revert(context.Background(), r, opts, QdiscSnapshot{}))
	assert.Empty(t, r.calls, "must not run commands in a gone namespace")
	assert.False(t, hasActiveNetfault(ns), "a new namespace reusing the id must not inherit the attack")
}

func TestRevert_IptablesChainAlreadyGoneSucceeds(t *testing.T) {
	ipv6Supported = func() bool { return true }
	defer func() { ipv6Supported = defaultIpv6Supported }()

	opts := &TcpResetOpts{
		Filter:     Filter{Include: []network.NetWithPortRange{mustParseNetWithPortRange("10.0.0.0/8", "*"), mustParseNetWithPortRange("fd00::/8", "*")}},
		Interfaces: []string{"eth0"},
	}
	chainGone := errors.New("iptables-restore v1.8.11 (nf_tables): Chain 'SB_TCP_RST_default' does not exist\nError occurred at line: 8")

	// a retried stop runs the delete script again after the first one removed the chains
	assert.NoError(t, Revert(context.Background(), &fakeRunner{netNsId: "chain-gone", err: chainGone}, opts, QdiscSnapshot{}))
	assert.Error(t, Revert(context.Background(), &fakeRunner{netNsId: "chain-gone", err: errors.New("iptables-restore: permission denied")}, opts, QdiscSnapshot{}))
	builtinGone := errors.New("iptables-restore v1.8.11 (nf_tables): Chain 'FORWARD' does not exist\nError occurred at line: 4")
	assert.Error(t, Revert(context.Background(), &fakeRunner{netNsId: "chain-gone", err: builtinGone}, opts, QdiscSnapshot{}), "only a chain the revert removes may be missing")
	_, err := Apply(context.Background(), &fakeRunner{netNsId: "chain-gone", err: chainGone}, opts)
	assert.Error(t, err, "only a revert may ignore it")
}

// failingTableRunner fails every iptables-restore of the given table, like iptables-restore does
// when that table's chain is already gone, and records the other calls.
type failingTableRunner struct {
	fakeRunner
	table string
	err   error
}

func (r *failingTableRunner) run(ctx context.Context, args []string, cmds []string) (string, error) {
	r.calls = append(r.calls, recordedCall{args: args, cmds: cmds})
	if len(cmds) > 0 && cmds[0] == "*"+r.table {
		return "", r.err
	}
	return "", nil
}

func TestRevert_MangleChainAlreadyGoneStillRevertsFilter(t *testing.T) {
	ipv6Supported = func() bool { return false }
	defer func() { ipv6Supported = defaultIpv6Supported }()

	opts := &TcpResetOpts{
		Filter:         Filter{Include: []network.NetWithPortRange{mustParseNetWithPortRange("10.0.0.0/8", "*")}},
		Interfaces:     []string{"eth0"},
		UseMangleChain: true,
	}
	r := &failingTableRunner{
		fakeRunner: fakeRunner{netNsId: "mangle-gone"},
		table:      "mangle",
		err:        errors.New("iptables-restore v1.8.11 (nf_tables): Chain 'SB_TCP_RST_M_default' does not exist\nError occurred at line: 8"),
	}

	require.NoError(t, Revert(context.Background(), r, opts, QdiscSnapshot{}))

	var tables []string
	for _, c := range r.calls {
		tables = append(tables, c.cmds[0])
	}
	assert.Equal(t, []string{"*mangle", "*filter"}, tables, "the filter table must be reverted after the mangle table failed")
}

func TestSplitIptablesTables(t *testing.T) {
	assert.Equal(t, [][]string{
		{"*mangle", "-X M", "COMMIT"},
		{"*filter", "-X F", "COMMIT"},
	}, splitIptablesTables([]string{"*mangle", "-X M", "COMMIT", "*filter", "-X F", "COMMIT"}))
}

func TestCondenseNetWithPortRange_keepsLargerNetworkWithTheSameAddress(t *testing.T) {
	// 10.0.0.5 and 10.0.1.5 merge to 10.0.0.0/23, which holds the address of 10.0.0.0/8 but not the whole network:
	// condensing must keep the /8, not replace it with the /23.
	nwps := []network.NetWithPortRange{
		mustParseNetWithPortRange("10.0.0.0/8", "*"),
		mustParseNetWithPortRange("10.0.0.5/32", "*"),
		mustParseNetWithPortRange("10.0.1.5/32", "*"),
		mustParseNetWithPortRange("192.168.2.1/32", "80"),
	}

	got := CondenseNetWithPortRange(nwps, 3)

	assert.True(t, covered(got, mustParseNetWithPortRange("10.0.0.0/8", "*")), "10.0.0.0/8 is no longer covered: %v", got)
}

func TestCondenseNetWithPortRange_keepsPortExcludesOnAllAddresses(t *testing.T) {
	nwps := append(network.NewNetWithPortRanges(network.NetAny, network.PortRange{From: 22, To: 22}),
		mustParseNetWithPortRange("10.0.0.5/32", "22"),
		mustParseNetWithPortRange("10.0.1.5/32", "22"),
		mustParseNetWithPortRange("192.168.2.1/32", "80"),
		mustParseNetWithPortRange("192.168.3.1/32", "80"),
	)

	got := CondenseNetWithPortRange(nwps, 4)

	for _, any := range network.NewNetWithPortRanges(network.NetAny, network.PortRange{From: 22, To: 22}) {
		assert.True(t, covered(got, any), "%s is no longer covered: %v", any, got)
	}
}

// covered reports whether one of nwps covers all of want. It does not use NetWithPortRange.Contains, which the tests
// above check.
func covered(nwps []network.NetWithPortRange, want network.NetWithPortRange) bool {
	wantOnes, wantBits := want.Net.Mask.Size()
	return slices.ContainsFunc(nwps, func(nwp network.NetWithPortRange) bool {
		ones, bits := nwp.Net.Mask.Size()
		return bits == wantBits && ones <= wantOnes && nwp.Net.Contains(want.Net.IP) &&
			nwp.PortRange.From <= want.PortRange.From && nwp.PortRange.To >= want.PortRange.To
	})
}
