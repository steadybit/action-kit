// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2023 Steadybit GmbH

package netfault

import (
	"reflect"
	"testing"

	"github.com/steadybit/action-kit/go/action_kit_commons/network"
)

func Test_validateBatchCommands(t *testing.T) {
	if err := validateBatchCommands([]string{"qdisc add dev eth0 root", "filter add dev eth0"}); err != nil {
		t.Errorf("expected no error for clean commands, got %v", err)
	}
	if err := validateBatchCommands([]string{"qdisc add dev eth0 root\nqdisc del dev eth0 root"}); err == nil {
		t.Error("expected an error for a command containing a newline (injection)")
	}
	if err := validateBatchCommands([]string{"ok", "bad\rvalue"}); err == nil {
		t.Error("expected an error for a command containing a carriage return")
	}
}

func Test_getMask(t *testing.T) {
	tests := []struct {
		name      string
		portRange network.PortRange
		want      []string
	}{
		{
			name:      "any port",
			portRange: network.PortRangeAny,
			want:      []string{"0 0x0000"},
		},
		{
			name:      "single port",
			portRange: network.PortRange{From: 80, To: 80},
			want:      []string{"80 0xffff"},
		},
		{
			name:      "range",
			portRange: network.PortRange{From: 1000, To: 1999},
			want:      []string{"1000 0xfff8", "1008 0xfff0", "1024 0xfe00", "1536 0xff00", "1792 0xff80", "1920 0xffc0", "1984 0xfff0"},
		},
		{
			name:      "small range",
			portRange: network.PortRange{From: 8080, To: 8081},
			want:      []string{"8080 0xfffe"},
		},
		{
			name:      "highest port",
			portRange: network.PortRange{From: 65535, To: 65535},
			want:      []string{"65535 0xffff"},
		},
		{
			name:      "range up to the highest port",
			portRange: network.PortRange{From: 65280, To: 65535},
			want:      []string{"65280 0xff00"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := getMask(tt.portRange); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("getMask() = %v, want %v", got, tt.want)
			}
		})
	}
}
