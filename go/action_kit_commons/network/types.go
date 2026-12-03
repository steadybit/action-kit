// SPDX-License-Identifier: MIT
// SPDX-FileCopyrightText: 2024 Steadybit GmbH

package network

import (
	"bytes"
	"fmt"
	"net"
	"strconv"
	"strings"
)

var (
	NetAnyIpv4 = net.IPNet{IP: net.IPv4zero, Mask: net.CIDRMask(0, 32)}
	NetAnyIpv6 = net.IPNet{IP: net.IPv6zero, Mask: net.CIDRMask(0, 128)}
	NetAny     = []net.IPNet{NetAnyIpv4, NetAnyIpv6}
)

var (
	PortRangeAny = PortRange{From: 1, To: 65534}
)

type PortRange struct {
	From uint16
	To   uint16
}

func (p *PortRange) String() string {
	if p.From == p.To {
		return strconv.Itoa(int(p.From))
	}
	return fmt.Sprintf("%d-%d", p.From, p.To)
}

// IsAny reports whether the range is the "any port" wildcard (PortRangeAny).
// Callers use this to decide whether to emit a port selector at all — a rule
// scoped to "any port" must match portless protocols such as ICMP too.
func (p *PortRange) IsAny() bool {
	return *p == PortRangeAny
}

func (p *PortRange) Merge(other PortRange) PortRange {
	return PortRange{From: min(p.From, other.From), To: max(p.To, other.To)}
}

func (p *PortRange) Overlap(other PortRange) bool {
	return p.From <= other.To && p.To >= other.From
}

func (p *PortRange) Contains(port uint16) bool {
	return p.From <= port && p.To >= port
}

func (p *PortRange) IsNeighbor(other PortRange) bool {
	// int, as To+1 wraps to 0 for port 65535
	return int(p.To)+1 == int(other.From) || int(other.To)+1 == int(p.From)
}

func ParsePortRange(raw string) (PortRange, error) {
	parts := strings.Split(raw, "-")
	if len(parts) > 2 {
		return PortRange{}, fmt.Errorf("invalid port range \"%s\": invalid syntax", raw)
	}

	if parts[0] == "*" {
		return PortRangeAny, nil
	}

	from, err := strconv.Atoi(parts[0])
	if err != nil {
		return PortRange{}, fmt.Errorf("invalid port range \"%s\": invalid syntax", raw)
	}

	to := from
	if len(parts) == 2 && parts[1] != "" {
		to, err = strconv.Atoi(parts[1])
		if err != nil {
			return PortRange{}, fmt.Errorf("invalid port range \"%s\": invalid syntax", raw)
		}
	}

	if from < 1 || to > 65535 || from > to {
		return PortRange{}, fmt.Errorf("invalid port range \"%s\": not in range 1-65535", raw)
	}

	// Every port is the same as "*", so that it also matches portless protocols such as ICMP.
	if from == 1 && to >= int(PortRangeAny.To) {
		return PortRangeAny, nil
	}

	return PortRange{From: uint16(from), To: uint16(to)}, nil
}

func ParseCIDRs(raw []string) ([]net.IPNet, []string) {
	var cidrs []net.IPNet
	var nonCidrs []string

	for _, r := range raw {
		if len(r) == 0 {
			continue
		}

		if cidr, err := ParseCIDR(r); err == nil {
			cidrs = append(cidrs, *cidr)
		} else {
			nonCidrs = append(nonCidrs, r)
		}
	}

	return cidrs, nonCidrs
}

func ParseCIDR(s string) (*net.IPNet, error) {
	if _, cidr, err := net.ParseCIDR(s); err == nil {
		return cidr, nil
	}

	if ip := net.ParseIP(strings.TrimPrefix(strings.TrimSuffix(s, "]"), "[")); ip != nil {
		if cidr := IpToNet(ip); cidr != nil {
			return cidr, nil
		}
	}
	return nil, &net.ParseError{Type: "CIDR address", Text: s}
}

var (
	ipV4SingleAddressMask = net.CIDRMask(32, 32)
	ipV6SingleAddressMask = net.CIDRMask(128, 128)
)

func IpToNet(ip net.IP) *net.IPNet {
	if v4 := ip.To4(); v4 != nil {
		return &net.IPNet{IP: v4, Mask: ipV4SingleAddressMask}
	} else if v6 := ip.To16(); v6 != nil {
		return &net.IPNet{IP: v6, Mask: ipV6SingleAddressMask}
	}
	return nil
}

func IpsToNets(ips []net.IP) []net.IPNet {
	var nets []net.IPNet
	for _, ip := range ips {
		if n := IpToNet(ip); n != nil {
			nets = append(nets, *n)
		}
	}
	return nets
}

type NetWithPortRange struct {
	Net       net.IPNet
	PortRange PortRange
	Comment   string
}

func (nwp NetWithPortRange) String() string {
	var sb strings.Builder
	sb.WriteString(nwp.Net.String())
	if !nwp.PortRange.IsAny() {
		sb.WriteString(" ")
		sb.WriteString(nwp.PortRange.String())
	}
	if nwp.Comment != "" {
		sb.WriteString(" # ")
		sb.WriteString(nwp.Comment)
	}
	return sb.String()
}

func (nwp NetWithPortRange) Overlap(other NetWithPortRange) bool {
	return (nwp.PortRange.Overlap(other.PortRange) && nwp.Net.Contains(other.Net.IP)) || (other.PortRange.Overlap(nwp.PortRange) && other.Net.Contains(nwp.Net.IP))
}

func (nwp NetWithPortRange) Contains(other NetWithPortRange) bool {
	return nwp.PortRange.Contains(other.PortRange.To) &&
		nwp.PortRange.Contains(other.PortRange.From) &&
		netContains(nwp.Net, other.Net)
}

// netContains reports whether a covers all of b: b's address lies in a, and b's prefix is at least as long as a's.
// Testing the address alone is not enough: 0.0.0.0/4 holds the address of 0.0.0.0/0, but not the whole network.
func netContains(a, b net.IPNet) bool {
	onesA, bitsA := a.Mask.Size()
	onesB, bitsB := b.Mask.Size()
	size := max(bitsA, bitsB)
	return a.Contains(b.IP) && onesA+size-bitsA <= onesB+size-bitsB
}

func NewNetWithPortRanges(nets []net.IPNet, portRanges ...PortRange) []NetWithPortRange {
	var result []NetWithPortRange
	for _, n := range nets {
		for _, portRange := range portRanges {
			result = append(result, NetWithPortRange{
				Net:       n,
				PortRange: portRange,
			})
		}
	}
	return result
}

func (nwp NetWithPortRange) Compare(b NetWithPortRange) int {
	if c := bytes.Compare(nwp.Net.IP, b.Net.IP); c != 0 {
		return c
	}
	if nwp.PortRange.From < b.PortRange.From {
		return -1
	}
	if nwp.PortRange.From > b.PortRange.From {
		return 1
	}
	if nwp.PortRange.To < b.PortRange.To {
		return -1
	}
	if nwp.PortRange.To > b.PortRange.To {
		return 1
	}
	return 0
}

func (nwp NetWithPortRange) Merge(b NetWithPortRange) NetWithPortRange {
	return NetWithPortRange{
		Net:       mergeIPNet(nwp.Net, b.Net),
		PortRange: nwp.PortRange.Merge(b.PortRange),
	}
}

func mergeIPNet(a net.IPNet, b net.IPNet) net.IPNet {
	onesA, sizeA := a.Mask.Size()
	onesB, sizeB := b.Mask.Size()

	size := max(sizeA, sizeB)
	onesA += size - sizeA
	onesB += size - sizeB
	ones := min(onesA, onesB)

	ipA := a.IP.To4()
	ipB := b.IP.To4()
	if ipA == nil || ipB == nil {
		ipA = a.IP.To16()
		ipB = b.IP.To16()
	} else if size == 128 {
		ones = max(0, ones-96)
		size = 32
	}

	for i := ones; i > 0; i-- {
		mask := net.CIDRMask(i, size)
		ip := ipA.Mask(mask)

		if ip.Equal(ipB.Mask(mask)) {
			return net.IPNet{IP: ip, Mask: mask}
		}
	}
	return net.IPNet{IP: make([]byte, len(ipA)), Mask: net.CIDRMask(0, size)}
}
