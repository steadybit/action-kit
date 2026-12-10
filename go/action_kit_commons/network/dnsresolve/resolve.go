// Copyright 2025 steadybit GmbH. All rights reserved.
//go:build !windows

package dnsresolve

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/rs/zerolog/log"
)

type Resolver interface {
	Resolve(ctx context.Context, hostnames ...string) ([]net.IP, error)
}

func Resolve(ctx context.Context, hostnames ...string) ([]net.IP, error) {
	return NewDig().Resolve(ctx, hostnames...)
}

type dig interface {
	run(ctx context.Context, arg []string, stdin io.Reader) ([]byte, error)
}

func resolve(ctx context.Context, d dig, hostnames ...string) ([]net.IP, error) {
	if len(hostnames) == 0 {
		return nil, nil
	}

	unresolved := make([]string, 0, len(hostnames))
	var invalid []string
	var sb strings.Builder
	for _, hostname := range hostnames {
		// Reject empty hostnames and any containing whitespace: hostnames are written
		// line-by-line into dig's `-f-` stdin, so a space or newline would inject an
		// additional dig query. Valid DNS hostnames never contain whitespace.
		if len(strings.TrimSpace(hostname)) == 0 || strings.ContainsFunc(hostname, unicode.IsSpace) {
			invalid = append(invalid, hostname)
			continue
		}
		sb.WriteString(hostname)
		sb.WriteString(" A\n")
		sb.WriteString(hostname)
		sb.WriteString(" AAAA\n")
		unresolved = append(unresolved, hostname)
	}

	if len(invalid) > 0 {
		return nil, fmt.Errorf("could not resolve invalid hostnames: \"%s\"", strings.Join(invalid, "\", \""))
	}

	outb, err := d.run(ctx, []string{"-f-", fmt.Sprintf("+timeout=%d", dnsTimeout()), "+noall", "+nottlid", "+answer"}, strings.NewReader(sb.String()))
	log.Trace().Bytes("output", outb).Err(err).Msg("dig result")

	var resolved []net.IP
	var messages []string
	// owner names (lowercase, no trailing dot) that have at least one A/AAAA record
	addressed := make(map[string]struct{})
	// CNAME alias -> target (lowercase, no trailing dot)
	cnames := make(map[string]string)

	scanner := bufio.NewScanner(bytes.NewReader(outb))
	for scanner.Scan() {
		line := scanner.Text()
		if after, ok := strings.CutPrefix(line, ";;"); ok {
			messages = append(messages, strings.TrimSpace(after))
			continue
		} else if fields := strings.Fields(line); len(fields) >= 4 {
			name := normalizeName(fields[0])
			if strings.EqualFold(fields[2], "CNAME") {
				// Only the final A/AAAA records are returned; the CNAME chain is just used
				// to attribute those addresses to the originally requested hostname.
				cnames[name] = normalizeName(fields[3])
				continue
			}
			ip := net.ParseIP(fields[3])
			if ip == nil {
				// Skip lines whose answer isn't a valid IP rather than appending a nil IP.
				continue
			}
			resolved = append(resolved, ip)
			addressed[name] = struct{}{}
		}
	}

	unresolved = slices.DeleteFunc(unresolved, func(hostname string) bool {
		return hasAddress(normalizeName(hostname), cnames, addressed)
	})

	if err != nil {
		detail := ""
		if len(messages) > 0 {
			detail = fmt.Sprintf("\n%s", strings.Join(messages, "\n"))
		}
		return nil, fmt.Errorf("could not resolve hostnames: %w%s", err, detail)
	}

	if len(unresolved) > 0 {
		return nil, fmt.Errorf("could not resolve hostnames: \"%s\"", strings.Join(unresolved, "\", \""))
	}

	slices.SortFunc(resolved, func(a, b net.IP) int {
		return bytes.Compare(a, b)
	})

	return resolved, nil
}

func normalizeName(name string) string {
	return strings.ToLower(strings.TrimSuffix(name, "."))
}

// hasAddress follows the CNAME chain starting at name and reports whether it ends in a
// name that has an A/AAAA record. A dangling CNAME or a CNAME loop yields false.
func hasAddress(name string, cnames map[string]string, addressed map[string]struct{}) bool {
	for hops := 0; hops <= len(cnames); hops++ {
		if _, ok := addressed[name]; ok {
			return true
		}
		next, ok := cnames[name]
		if !ok {
			return false
		}
		name = next
	}
	return false
}

func dnsTimeout() int {
	if s, _ := os.LookupEnv("STEADYBIT_EXTENSION_DIG_TIMEOUT"); s != "" {
		if timeout, err := strconv.Atoi(s); err == nil && timeout > 0 {
			return timeout
		}
		log.Warn().Msgf("Invalid DNS timeout value: %s, using default value of 5 seconds", s)
	}
	return 5
}
