package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runCovered builds testdata/covprog with -cover once, runs it with arg and returns its coverage
// meta-data and counters, the same files an extension serves on /coverage/meta and /coverage/counters.
func runCovered(t *testing.T, binary, arg string) ([]byte, []byte) {
	dir := t.TempDir()
	cmd := exec.Command(binary, arg)
	cmd.Env = append(os.Environ(), "GOCOVERDIR="+dir)
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, string(out))

	read := func(pattern string) []byte {
		matches, err := filepath.Glob(filepath.Join(dir, pattern))
		require.NoError(t, err)
		require.Len(t, matches, 1, pattern)
		data, err := os.ReadFile(matches[0])
		require.NoError(t, err)
		return data
	}
	return read("covmeta.*"), read("covcounters.*")
}

func TestCoverage_accumulates_runs(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "covprog")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	out, err := exec.Command("go", "build", "-cover", "-o", binary, "./testdata/covprog").CombinedOutput()
	require.NoError(t, err, string(out))

	dir := filepath.Join(t.TempDir(), "covdata")
	report := filepath.Join(t.TempDir(), "report.out")

	meta, counters := runCovered(t, binary, "first")
	require.NoError(t, addCoverageRun(dir, meta, counters))
	require.NoError(t, writeCoverageReport(dir, report))
	assert.Equal(t, map[string]bool{"first": true, "second": false}, coveredBranches(t, report))

	meta, counters = runCovered(t, binary, "second")
	require.NoError(t, addCoverageRun(dir, meta, counters))
	require.NoError(t, writeCoverageReport(dir, report))
	assert.Equal(t, map[string]bool{"first": true, "second": true}, coveredBranches(t, report), "the second run must add to the report, not replace it")
}

// coveredBranches reads the text report and tells, per branch of covprog, whether it was executed.
// The first branch is the block containing line 11, the second the one containing line 13. Matching on the
// contained line rather than the block's start keeps this independent of where the Go version places block
// boundaries (Go 1.27 starts them a line later than Go 1.26).
func coveredBranches(t *testing.T, report string) map[string]bool {
	data, err := os.ReadFile(report)
	require.NoError(t, err)
	covered := map[string]bool{"first": false, "second": false}
	for _, line := range strings.Split(string(data), "\n") {
		_, block, found := strings.Cut(line, "covprog/main.go:")
		if !found {
			continue
		}
		// block is "startLine.startCol,endLine.endCol numStmts count"
		fields := strings.Fields(block)
		require.Len(t, fields, 3, line)
		if fields[2] == "0" {
			continue
		}
		start, end, _ := strings.Cut(fields[0], ",")
		startLine := lineOf(t, start)
		endLine := lineOf(t, end)
		if startLine <= 11 && 11 <= endLine {
			covered["first"] = true
		}
		if startLine <= 13 && 13 <= endLine {
			covered["second"] = true
		}
	}
	return covered
}

// lineOf returns the line of a "line.col" position in a coverage report.
func lineOf(t *testing.T, pos string) int {
	l, _, _ := strings.Cut(pos, ".")
	n, err := strconv.Atoi(l)
	require.NoError(t, err, pos)
	return n
}
