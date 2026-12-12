// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const nativeShimImportPrefix = "github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2/internal/native/"

func targetContext(goos, goarch string, cgo bool, tags ...string) *build.Context {
	ctx := build.Default
	ctx.GOOS, ctx.GOARCH, ctx.CgoEnabled = goos, goarch, cgo
	ctx.BuildTags, ctx.ToolTags = tags, nil
	return &ctx
}

func matchesTarget(t *testing.T, ctx *build.Context, path string) bool {
	t.Helper()
	ok, err := ctx.MatchFile(filepath.Dir(path), filepath.Base(path))
	require.NoError(t, err, path)
	return ok
}

// TestNativeDriverSelection pins which targets bind the driver and which archive each one links.
// CI executes only one of these targets, so the rest are checked by evaluating build constraints.
func TestNativeDriverSelection(t *testing.T) {
	links, err := filepath.Glob("link_*.go")
	require.NoError(t, err)

	for _, tc := range []struct {
		name   string
		ctx    *build.Context
		native bool
		link   string
	}{
		{"linux/amd64 glibc", targetContext("linux", "amd64", true), true, "link_linux_amd64.go"},
		{"linux/amd64 musl", targetContext("linux", "amd64", true, "musl"), true, "link_musl_linux_amd64.go"},
		{"linux/arm64 glibc", targetContext("linux", "arm64", true), true, "link_linux_arm64.go"},
		{"linux/arm64 musl", targetContext("linux", "arm64", true, "musl"), true, "link_musl_linux_arm64.go"},
		{"linux/riscv64", targetContext("linux", "riscv64", true), false, ""},
		{"darwin/arm64", targetContext("darwin", "arm64", true), true, "link_darwin_arm64.go"},
		{"darwin/arm64 ignores musl tag", targetContext("darwin", "arm64", true, "musl"), true, "link_darwin_arm64.go"},
		{"linux/amd64 musl without cgo", targetContext("linux", "amd64", false, "musl"), false, ""},
		{"linux/arm64 musl without cgo", targetContext("linux", "arm64", false, "musl"), false, ""},
		{"windows/amd64 musl", targetContext("windows", "amd64", true, "musl"), false, ""},
		{"android/arm64 musl", targetContext("android", "arm64", true, "musl"), false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			native := matchesTarget(t, tc.ctx, "driver_native.go")
			require.Equal(t, tc.native, native, "driver_native.go selection")
			require.NotEqual(t, native, matchesTarget(t, tc.ctx, "driver_stub.go"),
				"exactly one of driver_native.go and driver_stub.go must build")

			var selected []string
			for _, link := range links {
				if matchesTarget(t, tc.ctx, link) {
					selected = append(selected, link)
				}
			}
			if tc.link == "" {
				require.Empty(t, selected)
				return
			}
			require.Equal(t, []string{tc.link}, selected)

			file, err := parser.ParseFile(token.NewFileSet(), tc.link, nil, parser.ImportsOnly)
			require.NoError(t, err)
			var shims int
			for _, spec := range file.Imports {
				importPath, err := strconv.Unquote(spec.Path.Value)
				require.NoError(t, err)
				if shim, ok := strings.CutPrefix(importPath, nativeShimImportPrefix); ok {
					shims++
					require.True(t, matchesTarget(t, tc.ctx, filepath.Join("internal", "native", shim, "link.go")),
						"%s imports shim %s, which this target excludes", tc.link, shim)
				}
			}
			require.Equal(t, 1, shims, "%s must import exactly one callback shim", tc.link)
		})
	}
}

// TestDriverBuildConstraintsAgree keeps every file split between the driver-backed and diagnostic
// builds on the same predicate as driver_native.go or driver_stub.go. A file that drifts would
// break only the targets CI does not compile. Link selectors and target-specific tests carry their
// own constraints.
func TestDriverBuildConstraintsAgree(t *testing.T) {
	native, stub := buildLine(t, "driver_native.go"), buildLine(t, "driver_stub.go")
	for _, dir := range []string{".", "e2e"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		require.NoError(t, err)
		for _, file := range files {
			if dir == "." && (strings.HasPrefix(file, "link_") || file == "driver_musl_test.go") {
				continue
			}
			if line := buildLine(t, file); line != "" {
				require.Contains(t, []string{native, stub}, line, file)
			}
		}
	}
}

func buildLine(t *testing.T, path string) string {
	t.Helper()
	content, err := os.ReadFile(path)
	require.NoError(t, err)
	for line := range strings.Lines(string(content)) {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "package ") {
			break
		}
		if strings.HasPrefix(line, "//go:build ") {
			return line
		}
	}
	return ""
}
