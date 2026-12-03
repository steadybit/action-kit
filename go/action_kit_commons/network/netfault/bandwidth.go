// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2025 Steadybit GmbH
//go:build !windows

package netfault

import (
	"fmt"
	"reflect"
	"regexp"
	"strings"

	"github.com/rs/zerolog/log"
)

type LimitBandwidthOpts struct {
	Filter
	ExecutionContext
	Bandwidth  string
	Interfaces []string
}

func (o *LimitBandwidthOpts) toExecutionContext() ExecutionContext {
	return o.ExecutionContext
}

func (o *LimitBandwidthOpts) doesConflictWith(opts Opts) bool {
	other, ok := opts.(*LimitBandwidthOpts)

	if !ok {
		return true
	}

	if o.Bandwidth != other.Bandwidth {
		return true
	}

	if !reflect.DeepEqual(o.Filter, other.Filter) {
		return true
	}

	if !reflect.DeepEqual(o.Interfaces, other.Interfaces) {
		return true
	}

	return false
}

func (o *LimitBandwidthOpts) tcRootQdiscInterfaces() []string {
	return o.Interfaces
}

func (o *LimitBandwidthOpts) tcCommands(mode mode) ([]string, error) {
	var cmds []string

	expression, err := regexp.Compile("^[0-7]bit$")
	if err != nil {
		return nil, err
	}
	if expression.MatchString(o.Bandwidth) {
		return nil, fmt.Errorf("TC does not support rate settings below 8bit/s. (%s)", o.Bandwidth)
	}

	filter := optimizeFilter(o.Filter)
	for _, ifc := range o.Interfaces {
		cmds = append(cmds, fmt.Sprintf("qdisc %s dev %s root handle 1: htb default 30", rootQdiscVerb(mode), ifc))
		cmds = append(cmds, fmt.Sprintf("class %s dev %s parent 1: classid %s htb rate %s", mode, ifc, handleInclude, o.Bandwidth))

		filterCmds, err := tcCommandsForFilter(mode, filter, ifc)
		if err != nil {
			return nil, err
		}
		cmds = append(cmds, filterCmds...)
	}
	reorderForMode(cmds, mode)

	if len(o.Interfaces) > 0 && len(cmds)/len(o.Interfaces) > maxTcCommands {
		log.Trace().Strs("cmds", cmds).Msg("too many tc commands")
		return nil, &ErrTooManyTcCommands{Count: len(cmds), Interfaces: len(o.Interfaces)}
	}
	return cmds, nil
}

func (o *LimitBandwidthOpts) String() string {
	var sb strings.Builder
	sb.WriteString("limit bandwidth to ")
	sb.WriteString(o.Bandwidth)
	sb.WriteString(" (interfaces: ")
	sb.WriteString(strings.Join(o.Interfaces, ", "))
	sb.WriteString(")")
	writeStringForFilters(&sb, optimizeFilter(o.Filter))
	return sb.String()
}
