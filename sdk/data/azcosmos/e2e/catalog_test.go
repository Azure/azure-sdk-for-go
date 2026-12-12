// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && ((darwin && !ios && arm64) || (linux && !android && (amd64 || arm64)))

package e2e

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	internale2e "github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2/internal/e2e"
	"github.com/stretchr/testify/require"
)

// TestImplementationMapMatchesCompiledTests checks the map against the current test binary's
// inventory, including its build constraints. It runs without an emulator.
func TestImplementationMapMatchesCompiledTests(t *testing.T) {
	compiled := compiledTestNames(t)

	catalog, err := internale2e.LoadCatalog()
	require.NoError(t, err)

	err = internale2e.Validate(catalog, internale2e.Implementations, compiled)
	require.NoError(t, err)
}

// TestCoverageReportListsEveryScenario documents the exact covered/blocked/not-applicable matrix
// in test output, satisfying "the task documents covered, blocked, and intentionally
// non-applicable scenario IDs" without requiring a human to read implementations.go directly.
func TestCoverageReportListsEveryScenario(t *testing.T) {
	catalog, err := internale2e.LoadCatalog()
	require.NoError(t, err)
	require.NoError(t, internale2e.Validate(catalog, internale2e.Implementations, compiledTestNames(t)))

	report := internale2e.Coverage(catalog, internale2e.Implementations)
	require.Equal(t, len(catalog.Scenarios), len(report.Active)+len(report.Blocked)+len(report.NotApplicable))
	t.Log("\n" + report.String())
}

func TestCompiledTestNamesUsesCurrentBinary(t *testing.T) {
	t.Setenv("PATH", "")
	t.Chdir(t.TempDir())

	names := compiledTestNames(t)
	require.Contains(t, names, "TestImplementationMapMatchesCompiledTests")
	require.Contains(t, names, "TestCoverageReportListsEveryScenario")
	require.Contains(t, names, "TestCompiledTestNamesUsesCurrentBinary")
}

// compiledTestNames lists tests from the current executable, preserving its build constraints
// without starting another Go build.
func compiledTestNames(t *testing.T) map[string]bool {
	t.Helper()

	executable, err := os.Executable()
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, executable, "-test.list=^Test").CombinedOutput()
	require.NoErrorf(t, err, "listing compiled tests failed: %s", output)

	names := make(map[string]bool)
	for _, line := range strings.Split(string(output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line == "ok" || strings.HasPrefix(line, "ok  \t") || !strings.HasPrefix(line, "Test") {
			continue
		}
		names[line] = true
	}
	require.NotEmpty(t, names, "test binary reported no compiled tests; output was: %s", output)
	return names
}
