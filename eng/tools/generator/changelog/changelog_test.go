// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package changelog

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Azure/azure-sdk-for-go/eng/tools/internal/delta"
	"github.com/Azure/azure-sdk-for-go/eng/tools/internal/exports"
	"github.com/Azure/azure-sdk-for-go/eng/tools/internal/report"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSortFuncItem(t *testing.T) {
	get := "PrivateEndpointConnectionsClientGetResponse, error"
	beginDelete := "*runtime.Poller[PrivateEndpointConnectionsClientDeleteResponse], error"
	beginCreate := "*runtime.Poller[PrivateEndpointConnectionsClientCreateResponse], error"
	newListPager := "*runtime.Pager[PrivateEndpointConnectionsClientListResponse]"
	newClient := "*PrivateEndpointConnectionsClient, error"

	s := map[string]exports.Func{
		"*PrivateEndpointConnectionsClient.Get": {
			Returns: &get,
		},
		"*PrivateEndpointConnectionsClient.BeginDelete": {
			Returns: &beginDelete,
		},
		"*PrivateEndpointConnectionsClient.BeginCreate": {
			Returns: &beginCreate,
		},
		"*PrivateEndpointConnectionsClient.NewListPager": {
			Returns: &newListPager,
		},
		"NewPrivateEndpointConnectionsClient": {
			Returns: &newClient,
		},
	}

	sortResult := SortFuncItem(s)
	expected := []string{
		"NewPrivateEndpointConnectionsClient",
		"*PrivateEndpointConnectionsClient.BeginCreate",
		"*PrivateEndpointConnectionsClient.BeginDelete",
		"*PrivateEndpointConnectionsClient.Get",
		"*PrivateEndpointConnectionsClient.NewListPager",
	}
	assert.Equal(t, expected, sortResult)
}

func TestRemovedConstAndTypeAlias(t *testing.T) {
	removedConst := delta.Content{
		Content: exports.Content{
			Consts: map[string]exports.Const{
				"ConstA": {
					Type: "Const",
				},
				"ConstB": {
					Type: "Const",
				},
				"ConstC": {
					Type: "Const",
				},
				"RemovedTypeAliasA": {
					Type: "RemovedTypeAlias",
				},
				"RemovedTypeAliasB": {
					Type: "RemovedTypeAlias",
				},
			},
			TypeAliases: map[string]exports.TypeAlias{
				"RemovedTypeAlias": {
					UnderlayingType: "string",
				},
			},
		},
	}

	actual := getRemovedContent(&removedConst)
	expected := []string{
		"`ConstA`, `ConstB`, `ConstC` from enum `Const` has been removed",
		"Enum `RemovedTypeAlias` has been removed",
	}
	assert.Equal(t, expected, actual)
}

func TestCombineSimilarItem(t *testing.T) {
	r := &report.Package{
		AdditiveChanges: &report.AdditiveChanges{
			Added: &delta.Content{
				Content: exports.Content{
					Structs: map[string]exports.Struct{
						"Struct": {
							AnonymousFields: []string{"AnonymousA", "AnonymousB"},
							Fields: map[string]string{
								"FieldB": "",
								"FieldA": "",
							},
						},
					},
				},
			},
		},
		BreakingChanges: &report.BreakingChanges{
			Removed: &delta.Content{
				Content: exports.Content{
					Structs: map[string]exports.Struct{
						"RemovedStruct": {
							AnonymousFields: []string{"RemovedAnonymousA", "RemovedAnonymousB"},
							Fields: map[string]string{
								"RemovedFieldB": "",
								"RemovedFieldA": "",
							},
						},
					},
				},
			},
		},
	}
	actual := writeChangelogForPackage(r, nil)
	expected := "### Breaking Changes\n\n- Field `RemovedAnonymousA`, `RemovedAnonymousB` of struct `RemovedStruct` has been removed\n- Field `RemovedFieldA`, `RemovedFieldB` of struct `RemovedStruct` has been removed\n\n### Features Added\n\n- New anonymous field `AnonymousA`, `AnonymousB` in struct `Struct`\n- New field `FieldA`, `FieldB` in struct `Struct`\n"
	assert.Equal(t, expected, actual)
}

func TestFormatAPIVersions(t *testing.T) {
	assert.Equal(t, "", formatAPIVersions(nil))
	assert.Equal(t, "", formatAPIVersions(map[string]string{}))
	assert.Equal(t, "", formatAPIVersions(map[string]string{"": "2026-01-01", "Compute": ""}))

	assert.Equal(t,
		"Package API version: Microsoft.Storage to `2026-09-01`.",
		formatAPIVersions(map[string]string{"Microsoft.Storage": "2026-09-01"}),
	)

	assert.Equal(t,
		"Package API versions: Microsoft.Compute to `2018-10-01` and Microsoft.Network to `2026-03-01`.",
		formatAPIVersions(map[string]string{
			"Microsoft.Network": "2026-03-01",
			"Microsoft.Compute": "2018-10-01",
		}),
	)

	assert.Equal(t,
		"Package API versions: Compute to `2026-03-01`, Disk to `2026-03-02`, and Gallery to `2025-12-03`.",
		formatAPIVersions(map[string]string{
			"Gallery": "2025-12-03",
			"Compute": "2026-03-01",
			"Disk":    "2026-03-02",
		}),
	)
}

func TestReadAPIVersions(t *testing.T) {
	t.Run("missing metadata file returns nil", func(t *testing.T) {
		dir := t.TempDir()
		got, err := readAPIVersions(dir)
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("root metadata file is ignored", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "_metadata.json"), []byte(`{"apiVersions":{"Compute":"2026-03-01"}}`), 0644))
		got, err := readAPIVersions(dir)
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("subfolder metadata file is ignored", func(t *testing.T) {
		dir := t.TempDir()
		sub := filepath.Join(dir, "sub", "testdata")
		require.NoError(t, os.MkdirAll(sub, 0755))
		require.NoError(t, os.WriteFile(filepath.Join(sub, "_metadata.json"), []byte(`{"apiVersions":{"Compute":"2026-03-01"}}`), 0644))
		got, err := readAPIVersions(dir)
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("legacy singular apiVersion only returns nil", func(t *testing.T) {
		dir := t.TempDir()
		testdataDir := filepath.Join(dir, "testdata")
		require.NoError(t, os.MkdirAll(testdataDir, 0755))
		require.NoError(t, os.WriteFile(filepath.Join(testdataDir, "_metadata.json"), []byte(`{"apiVersion":"2025-09-01","emitterVersion":"0.4.10"}`), 0644))
		got, err := readAPIVersions(dir)
		require.NoError(t, err)
		assert.Nil(t, got)
	})

	t.Run("valid apiVersions dict", func(t *testing.T) {
		dir := t.TempDir()
		testdataDir := filepath.Join(dir, "testdata")
		require.NoError(t, os.MkdirAll(testdataDir, 0755))
		content := `{"apiVersions":{"Compute":"2026-03-01","Disk":"2026-03-02","Gallery":"2025-12-03"},"emitterVersion":"0.18.0"}`
		require.NoError(t, os.WriteFile(filepath.Join(testdataDir, "_metadata.json"), []byte(content), 0644))
		got, err := readAPIVersions(dir)
		require.NoError(t, err)
		assert.Equal(t, map[string]string{
			"Compute": "2026-03-01",
			"Disk":    "2026-03-02",
			"Gallery": "2025-12-03",
		}, got)
	})

	t.Run("invalid JSON returns error", func(t *testing.T) {
		dir := t.TempDir()
		testdataDir := filepath.Join(dir, "testdata")
		require.NoError(t, os.MkdirAll(testdataDir, 0755))
		require.NoError(t, os.WriteFile(filepath.Join(testdataDir, "_metadata.json"), []byte(`{invalid`), 0644))
		_, err := readAPIVersions(dir)
		require.Error(t, err)
	})
}

func TestWriteChangelogForPackageWithAPIVersions(t *testing.T) {
	apiVersions := map[string]string{
		"Compute": "2026-03-01",
		"Disk":    "2026-03-02",
		"Gallery": "2025-12-03",
	}

	t.Run("breaking and additive changes", func(t *testing.T) {
		c := Changelog{
			Modified: &report.Package{
				BreakingChanges: &report.BreakingChanges{
					Removed: &delta.Content{
						CompleteStructs: []string{"OldStruct"},
						Content: exports.Content{
							Structs: map[string]exports.Struct{
								"OldStruct": {},
							},
						},
					},
				},
				AdditiveChanges: &report.AdditiveChanges{
					Added: &delta.Content{
						CompleteStructs: []string{"NewStruct"},
						Content: exports.Content{
							Structs: map[string]exports.Struct{
								"NewStruct": {},
							},
						},
					},
				},
			},
			APIVersions: apiVersions,
		}
		expected := "### Breaking Changes\n\n- Struct `OldStruct` has been removed\n\n### Features Added\n\n- Package API versions: Compute to `2026-03-01`, Disk to `2026-03-02`, and Gallery to `2025-12-03`.\n- New struct `NewStruct`\n"
		assert.Equal(t, expected, c.ToCompactMarkdown())
	})

	t.Run("breaking changes only still includes Features Added", func(t *testing.T) {
		c := Changelog{
			Modified: &report.Package{
				BreakingChanges: &report.BreakingChanges{
					Removed: &delta.Content{
						CompleteStructs: []string{"OldStruct"},
						Content: exports.Content{
							Structs: map[string]exports.Struct{
								"OldStruct": {},
							},
						},
					},
				},
			},
			APIVersions: map[string]string{"Microsoft.Storage": "2026-09-01"},
		}
		expected := "### Breaking Changes\n\n- Struct `OldStruct` has been removed\n\n### Features Added\n\n- Package API version: Microsoft.Storage to `2026-09-01`.\n"
		assert.Equal(t, expected, c.ToCompactMarkdown())
	})

	t.Run("empty diff with API versions includes Features Added", func(t *testing.T) {
		c := Changelog{
			Modified:    &report.Package{},
			APIVersions: map[string]string{"Microsoft.Storage": "2026-09-01"},
		}
		expected := "### Features Added\n\n- Package API version: Microsoft.Storage to `2026-09-01`.\n"
		assert.Equal(t, expected, c.ToCompactMarkdown())
	})

	t.Run("empty diff without API versions falls back to Other Changes", func(t *testing.T) {
		c := Changelog{
			Modified: &report.Package{},
		}
		assert.Equal(t, "### Other Changes\n", c.ToCompactMarkdown())
	})
}
