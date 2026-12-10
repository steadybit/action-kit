// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025 Steadybit GmbH
//go:build !windows

package dnsresolve

import (
	"context"
	"fmt"
	"io"
	"net"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestHostnameResolver_Resolve(t *testing.T) {
	steadybitIPs, _ := net.LookupIP("steadybit.com")
	for i, p := range steadybitIPs {
		steadybitIPs[i] = p.To16()
	}

	tests := []struct {
		hostnames []string
		want      []net.IP
		wantErr   assert.ErrorAssertionFunc
	}{
		{
			hostnames: []string{""},
			want:      []net.IP{},
			wantErr:   assert.Error,
		},
		{
			hostnames: []string{" "},
			wantErr:   assert.Error,
		},
		{
			hostnames: []string{"not-existing.local"},
			wantErr:   assert.Error,
		},
		{
			hostnames: []string{"127.0.0.1"},
			wantErr:   assert.Error,
		},
		{
			hostnames: []string{"steadybit.com"},
			want:      steadybitIPs,
			wantErr:   assert.NoError,
		},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprintf("Resolve(%+v)", tt.hostnames), func(t *testing.T) {
			got, err := NewDig().Resolve(context.Background(), tt.hostnames...)
			if !tt.wantErr(t, err, fmt.Sprintf("Resolve(ctx, %v)", tt.hostnames)) {
				return
			}
			assert.ElementsMatchf(t, tt.want, got, "Resolve(ctx, %v)", tt.hostnames)
		})
	}
}

func TestHostnameResolver_ResolveHostnames_errorhandling(t *testing.T) {
	tests := []struct {
		output  []byte
		err     error
		want    []net.IP
		wantErr assert.ErrorAssertionFunc
	}{
		{
			output: []byte(""),
			want:   []net.IP{},
			wantErr: func(t assert.TestingT, err error, i ...any) bool {
				return assert.ErrorContains(t, err, "could not resolve hostnames: \"steadybit.com\"", i...)
			},
		},
		{
			output: []byte(`STEADybit.com.          IN      A       141.193.213.11
STEADybit.com.          IN      A       141.193.213.10`),
			want:    []net.IP{net.ParseIP("141.193.213.11"), net.ParseIP("141.193.213.10")},
			wantErr: assert.NoError,
		},
		{
			output: []byte(`STEADybit.com.          IN      A       141.193.213.11
STEADybit.com.          IN      A       141.193.213.10`),
			want:    []net.IP{net.ParseIP("141.193.213.11"), net.ParseIP("141.193.213.10")},
			wantErr: assert.NoError,
		},
		{
			output: []byte(`;; communications error to 127.1.1.1#53: connection refused
;; communications error to 127.1.1.1#53: connection refused
;; communications error to 127.1.1.1#53: connection refused
;; no servers could be reached`),
			err:  &exec.ExitError{},
			want: []net.IP{},
			wantErr: func(t assert.TestingT, err error, i ...any) bool {
				return assert.ErrorContains(t, err, `could not resolve hostnames: <nil>
communications error to 127.1.1.1#53: connection refused
communications error to 127.1.1.1#53: connection refused
communications error to 127.1.1.1#53: connection refused
no servers could be reached`, i...)
			},
		},
	}

	for i, tt := range tests {
		t.Run(fmt.Sprintf("Resolve(%+v)", i), func(t *testing.T) {
			got, err := resolve(context.Background(), &mockDig{
				tt.output,
				tt.err,
			}, "steadybit.com")
			if !tt.wantErr(t, err) {
				return
			}
			assert.ElementsMatch(t, tt.want, got)
		})
	}
}

func TestHostnameResolver_cname(t *testing.T) {
	tests := []struct {
		name      string
		output    string
		hostnames []string
		want      []net.IP
		wantErr   string
	}{
		{
			name: "single CNAME",
			output: `www.example.com. IN CNAME example.com.
example.com. IN A 192.0.2.1`,
			hostnames: []string{"www.example.com"},
			want:      []net.IP{net.ParseIP("192.0.2.1")},
		},
		{
			name: "multi-hop CNAME with A and AAAA, mixed case",
			output: `WWW.example.com. IN CNAME cdn.example.net.
cdn.example.net. IN CNAME edge.example.net.
edge.example.net. IN A 192.0.2.1
edge.example.net. IN AAAA 2001:db8::1`,
			hostnames: []string{"www.EXAMPLE.com"},
			want:      []net.IP{net.ParseIP("192.0.2.1"), net.ParseIP("2001:db8::1")},
		},
		{
			name: "CNAME and plain host together",
			output: `www.example.com. IN CNAME example.com.
example.com. IN A 192.0.2.1
other.test. IN A 192.0.2.2`,
			hostnames: []string{"www.example.com", "other.test"},
			want:      []net.IP{net.ParseIP("192.0.2.1"), net.ParseIP("192.0.2.2")},
		},
		{
			name:      "dangling CNAME fails",
			output:    `www.example.com. IN CNAME missing.example.com.`,
			hostnames: []string{"www.example.com"},
			wantErr:   "could not resolve hostnames: \"www.example.com\"",
		},
		{
			name: "CNAME loop fails",
			output: `a.test. IN CNAME b.test.
b.test. IN CNAME a.test.`,
			hostnames: []string{"a.test"},
			wantErr:   "could not resolve hostnames: \"a.test\"",
		},
		{
			name: "only the dangling one is reported",
			output: `ok.test. IN CNAME target.test.
target.test. IN A 192.0.2.1
bad.test. IN CNAME missing.test.`,
			hostnames: []string{"ok.test", "bad.test"},
			wantErr:   "could not resolve hostnames: \"bad.test\"",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolve(context.Background(), &mockDig{output: []byte(tt.output)}, tt.hostnames...)
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
				return
			}
			assert.NoError(t, err)
			assert.ElementsMatch(t, tt.want, got)
		})
	}
}

func TestHostnameResolver_rejects_hostnames_with_whitespace(t *testing.T) {
	// Hostnames are written line-by-line into dig's stdin, so whitespace (esp. a newline)
	// must be rejected rather than injecting an extra query.
	for _, hostname := range []string{"evil.com\nqdisc-del", "with space", "tab\tname"} {
		_, err := resolve(context.Background(), &mockDig{}, hostname)
		assert.ErrorContains(t, err, "invalid hostnames", "hostname %q should be rejected", hostname)
	}
}

type mockDig struct {
	output []byte
	err    error
}

func (m mockDig) run(ctx context.Context, arg []string, stdin io.Reader) ([]byte, error) {
	return m.output, m.err
}
