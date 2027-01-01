// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package version

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Azure/azure-sdk-for-go/eng/tools/generator/repo"
	"github.com/go-git/go-git/v6"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProcessVersionUpdate_DuplicateChangelogVersionLeavesVersionFilesUnchanged(t *testing.T) {
	origFetch := fetchVersionTags
	t.Cleanup(func() { fetchVersionTags = origFetch })
	fetchVersionTags = func(moduleRelativePath string, sdkRepo repo.SDKRepository) ([]string, error) {
		return nil, nil
	}

	rootDir := t.TempDir()
	_, err := git.PlainInit(rootDir, false)
	require.NoError(t, err)

	packagePath := filepath.Join(rootDir, "sdk", "resourcemanager", "foo", "armfoo")
	require.NoError(t, os.MkdirAll(packagePath, 0755))

	initialVersionGo := `package armfoo

const (
	moduleName    = "github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/foo/armfoo"
	moduleVersion = "v1.3.0"
)
`
	initialChangelog := `# Release History

## 1.3.0 (Current)

### Features Added

- New feature

## 1.2.0 (2026-12-09)

### Features Added

- Previous feature
`
	versionGoPath := filepath.Join(packagePath, "version.go")
	changelogPath := filepath.Join(packagePath, "CHANGELOG.md")
	require.NoError(t, os.WriteFile(filepath.Join(packagePath, "go.mod"), []byte("module github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/foo/armfoo\n\ngo 1.23\n"), 0644))
	require.NoError(t, os.WriteFile(versionGoPath, []byte(initialVersionGo), 0644))
	require.NoError(t, os.WriteFile(changelogPath, []byte(initialChangelog), 0644))

	result, err := processVersionUpdate(rootDir, packagePath, "1.2.0", "", false)
	require.NoError(t, err)
	require.NotNil(t, result)
	assert.False(t, result.Success, "duplicate version in changelog should fail version update")
	assert.Contains(t, result.Message, "already exists in changelog")

	actualVersionGo, err := os.ReadFile(versionGoPath)
	require.NoError(t, err)
	assert.Equal(t, initialVersionGo, string(actualVersionGo), "version.go must remain unchanged when changelog validation fails")

	actualChangelog, err := os.ReadFile(changelogPath)
	require.NoError(t, err)
	assert.Equal(t, initialChangelog, string(actualChangelog), "CHANGELOG.md must remain unchanged when changelog validation fails")
}
