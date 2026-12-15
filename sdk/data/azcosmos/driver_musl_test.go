// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && linux && !android && (amd64 || arm64) && musl

package azcosmos

import (
	"debug/elf"
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestMuslBuildLinksMuslDriver checks that a musl-tagged build binds the driver and that the
// resulting binary carries no glibc dependency, which would mean the glibc archive was linked.
func TestMuslBuildLinksMuslDriver(t *testing.T) {
	require.True(t, driverAvailable)
	require.NoError(t, verifyDriverVersion())

	executable, err := os.Executable()
	require.NoError(t, err)
	binary, err := elf.Open(executable)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, binary.Close()) })

	for _, prog := range binary.Progs {
		if prog.Type == elf.PT_INTERP {
			interp := make([]byte, prog.Filesz)
			_, err := prog.ReadAt(interp, 0)
			require.NoError(t, err)
			require.Contains(t, string(interp), "ld-musl-", "dynamic loader")
		}
	}

	libraries, err := binary.ImportedLibraries()
	require.NoError(t, err)
	for _, library := range libraries {
		require.False(t, strings.HasPrefix(library, "libc.so.6") || strings.HasPrefix(library, "ld-linux"),
			"glibc library %q", library)
	}

	symbols, err := binary.DynamicSymbols()
	if err != nil {
		require.ErrorIs(t, err, elf.ErrNoSymbols)
	}
	for _, symbol := range symbols {
		require.False(t, strings.HasPrefix(symbol.Version, "GLIBC_"),
			"symbol %s requires glibc version %s", symbol.Name, symbol.Version)
	}
}
