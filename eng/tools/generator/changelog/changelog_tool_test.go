// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package changelog

import (
	"log"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/eng/tools/generator/repo"
	"github.com/Azure/azure-sdk-for-go/eng/tools/internal/exports"
	internalutils "github.com/Azure/azure-sdk-for-go/eng/tools/internal/utils"
	"github.com/Masterminds/semver"
	"github.com/go-git/go-git/v6"
	"github.com/go-git/go-git/v6/plumbing/object"
	"github.com/stretchr/testify/require"
)

func TestTypeToAny(t *testing.T) {
	oldExport, err := exports.Get("./testdata/old/toany")
	if err != nil {
		t.Fatal(err)
	}

	newExport, err := exports.Get("./testdata/new/toany")
	if err != nil {
		t.Fatal(err)
	}

	changelog, err := getChangelog(&oldExport, &newExport)
	if err != nil {
		t.Fatal(err)
	}

	FilterChangelog(changelog, TypeToAnyFilter)

	excepted := "### Breaking Changes\n\n- Type of `Client.M` has been changed from `map[string]string` to `map[string]any`\n\n### Features Added\n\n- Type of `Client.A` has been changed from `*int` to `any`\n"
	require.Equal(t, excepted, changelog.ToCompactMarkdown())
}

func TestFuncParameterChange(t *testing.T) {
	oldExport, err := exports.Get("./testdata/old/parameter")
	if err != nil {
		t.Fatal(err)
	}

	newExport, err := exports.Get("./testdata/new/parameter")
	if err != nil {
		t.Fatal(err)
	}

	changelog, err := getChangelog(&oldExport, &newExport)
	if err != nil {
		t.Fatal(err)
	}

	FilterChangelog(changelog, FuncFilter)

	excepted := "### Breaking Changes\n\n- Function `*Client.AfterAny` parameter(s) have been changed from `(ctx context.Context, resourceGroupName string, serviceName string, value interface{}, option ClientOption)` to `(ctx context.Context, resourceGroupName string, serviceName string, value any, option Option)`\n- Function `*Client.BeforeAny` parameter(s) have been changed from `(ctx context.Context, resourceGroupName string, serviceName string, value interface{}, option ClientOption)` to `(ctx context.Context, resourceGroupName string, serviceName any, value any, option ClientOption)`\n- Function `*Client.OnlyToAny` parameter(s) have been changed from `(ctx context.Context, resourceGroupName string, serviceName string, value interface{}, option ClientOption)` to `(ctx context.Context, resourceGroupName string, serviceName string, value any, option ClientOption)`\n"
	require.Equal(t, excepted, changelog.ToCompactMarkdown())
}

func TestFuncParameterOrderChange(t *testing.T) {
	oldExport, err := exports.Get("./testdata/old/paramorder")
	if err != nil {
		t.Fatal(err)
	}

	newExport, err := exports.Get("./testdata/new/paramorder")
	if err != nil {
		t.Fatal(err)
	}

	changelog, err := getChangelog(&oldExport, &newExport)
	if err != nil {
		t.Fatal(err)
	}

	FilterChangelog(changelog, FuncFilter)

	// Expected: Functions with parameter changes (type, name, or order) should be detected
	// Now the output includes parameter names to make it clear what changed
	// - NewListByServicePager: serviceName and resourceGroupName swapped (order change)
	// - OrderChanged: resourceGroupName, serviceName, subscriptionID -> serviceName, subscriptionID, resourceGroupName (order change)
	// - DifferentNames: oldName, newName -> firstName, lastName (name change)
	// - NoChange: should not appear (no change)
	excepted := "### Breaking Changes\n\n- Function `*AllPoliciesClient.DifferentNames` parameter(s) have been changed from `(oldName string, newName string)` to `(firstName string, lastName string)`\n- Function `*AllPoliciesClient.NewListByServicePager` parameter(s) have been changed from `(resourceGroupName string, serviceName string, options *AllPoliciesClientListByServiceOptions)` to `(serviceName string, resourceGroupName string, options *AllPoliciesClientListByServiceOptions)`\n- Function `*AllPoliciesClient.OrderChanged` parameter(s) have been changed from `(resourceGroupName string, serviceName string, subscriptionID string)` to `(serviceName string, subscriptionID string, resourceGroupName string)`\n"
	require.Equal(t, excepted, changelog.ToCompactMarkdown())
}

func TestGetAllVersionTags(t *testing.T) {
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	log.Printf("Using current directory as SDK root: %s", cwd)

	// create sdk repo ref
	sdkRepo, err := repo.OpenSDKRepository(internalutils.NormalizePath(cwd))
	if err != nil {
		t.Fatal(err)
	}

	tags, err := GetAllVersionTags("refs/tags/sdk/azidentity", sdkRepo)
	if err != nil {
		t.Fatal(err)
	}
	expected := "refs/tags/sdk/azidentity/v0.1.0"
	require.Contains(t, tags, expected)
	expected = "refs/tags/sdk/azidentity/v1.10.0"
	require.Contains(t, tags, expected)
	require.GreaterOrEqual(t, len(tags), 69)

	if tags, err = GetAllVersionTags("sdk/resourcemanager/network/armnetwork", sdkRepo); err != nil {
		t.Fatal(err)
	}
	expected = "refs/tags/sdk/resourcemanager/network/armnetwork/v0.1.0"
	require.Contains(t, tags, expected)
	expected = "refs/tags/sdk/resourcemanager/network/armnetwork/v7.0.0"
	require.Contains(t, tags, expected)
	require.GreaterOrEqual(t, len(tags), 30)
}

func TestGetExportsFromTag(t *testing.T) {
	// Test cases with different package paths and versions
	testCases := []struct {
		name        string
		packagePath string
		tag         string
	}{
		{
			name:        "IoT Firmware Defense v2.0.0-beta.1",
			packagePath: "sdk/resourcemanager/iotfirmwaredefense/armiotfirmwaredefense",
			tag:         "sdk/resourcemanager/iotfirmwaredefense/armiotfirmwaredefense/v2.0.0-beta.1",
		},
		{
			name:        "Compute Schedule v1.1.0",
			packagePath: "sdk/resourcemanager/computeschedule/armcomputeschedule",
			tag:         "sdk/resourcemanager/computeschedule/armcomputeschedule/v1.1.0",
		},
		{
			name:        "Edge Order v1.2.0",
			packagePath: "sdk\\resourcemanager\\edgeorder\\armedgeorder",
			tag:         "sdk/resourcemanager/edgeorder/armedgeorder/v1.2.0",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			// Call GetExportsFromTag
			exports, err := getExportsFromTag(tc.packagePath, tc.tag)

			// Should not error for valid tags
			require.NoError(t, err)
			require.NotNil(t, exports)

			// Log some information about the exports for debugging
			log.Printf("Test %s: Found exports for package %s at tag %s", tc.name, tc.packagePath, tc.tag)

			require.True(t, len(exports.Funcs) > 0 || len(exports.Structs) > 0,
				"Expected to find some exports in package")
		})
	}
}

func TestGetPreviousVersionTag(t *testing.T) {
	tags := []string{"v1.2.0", "v1.1.0-beta.1", "v1.0.0"}

	// Test preview - should return latest
	result := getPreviousVersionTag(true, tags)
	require.Equal(t, "v1.2.0", result)

	// Test stable - should return latest stable
	result = getPreviousVersionTag(false, tags)
	require.Equal(t, "v1.2.0", result)

	tags = []string{"v1.1.0-beta.2", "v1.1.0-beta.1", "v1.0.0"}

	// Test preview - should return latest beta
	result = getPreviousVersionTag(true, tags)
	require.Equal(t, "v1.1.0-beta.2", result)

	// Test stable - should return latest stable
	result = getPreviousVersionTag(false, tags)
	require.Equal(t, "v1.0.0", result)

	// Issue scenario: both 2.0.0-beta.1 and 2.0.0 exist (sorted descending by semver)
	// For preview, previousVersion should be the stable 2.0.0, NOT the beta
	tags = []string{"v2.0.0", "v2.0.0-beta.1", "v1.0.0"}

	result = getPreviousVersionTag(true, tags)
	require.Equal(t, "v2.0.0", result)

	result = getPreviousVersionTag(false, tags)
	require.Equal(t, "v2.0.0", result)
}

func TestSemverSortOrder(t *testing.T) {
	// Verify that semver sorting puts stable versions before pre-release versions
	// This is critical for GetAllVersionTags to return correctly ordered tags
	versions := []string{"1.0.0", "2.0.0-beta.1", "2.0.0", "2.0.0-beta.2"}
	vs := make([]*semver.Version, len(versions))
	for i, r := range versions {
		v, err := semver.NewVersion(r)
		require.NoError(t, err)
		vs[i] = v
	}
	sort.Sort(sort.Reverse(semver.Collection(vs)))

	// After descending sort: 2.0.0 should come before any 2.0.0-beta.x
	sorted := make([]string, len(vs))
	for i, v := range vs {
		sorted[i] = v.Original()
	}
	require.Equal(t, []string{"2.0.0", "2.0.0-beta.2", "2.0.0-beta.1", "1.0.0"}, sorted)
}

func TestUpdateLatestChangelogVersion(t *testing.T) {
	testCases := []struct {
		name              string
		initialContent    string
		newVersion        string
		taggedVersion     string
		tagCommitTime     time.Time
		githubReleaseDate string
		expectedContent   string
		expectError       bool
	}{
		{
			name: "Update untagged Current version",
			initialContent: `# Release History

## 1.0.0-beta.1 (Current)

### Features Added

- Added new feature X
- Added new feature Y

## 0.9.0 (2025-01-01)

### Features Added

- Initial release
`,
			newVersion: "1.0.0",
			expectedContent: `# Release History

## 1.0.0 (Current)

### Features Added

- Added new feature X
- Added new feature Y

## 0.9.0 (2025-01-01)

### Features Added

- Initial release
`,
			expectError: false,
		},
		{
			name: "Update untagged dated entry in-place to Current with same version",
			initialContent: `# Release History

## 1.2.0 (2026-12-20)

### Bugs Fixed

- Fixed bug A

## 1.1.0 (2025-12-01)

### Features Added

- Feature B
`,
			newVersion: "1.2.0",
			expectedContent: `# Release History

## 1.2.0 (Current)

### Bugs Fixed

- Fixed bug A

## 1.1.0 (2025-12-01)

### Features Added

- Feature B
`,
			expectError: false,
		},
		{
			name: "Prepends new Current entry when latest version is tagged",
			initialContent: `# Release History

## 1.2.0 (2026-12-09)

### Features Added

- Previous feature
`,
			newVersion:    "1.3.0",
			taggedVersion: "1.2.0",
			tagCommitTime: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
			expectedContent: `# Release History

## 1.3.0 (Current)

## 1.2.0 (2026-12-09)

### Features Added

- Previous feature
`,
			expectError: false,
		},
		{
			name: "Dates tagged Current entry and prepends new Current entry",
			initialContent: `# Release History

## 1.2.0 (Current)

### Features Added

- Published feature
`,
			newVersion:        "1.3.0",
			taggedVersion:     "1.2.0",
			tagCommitTime:     time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
			githubReleaseDate: "2026-12-09",
			expectedContent: `# Release History

## 1.3.0 (Current)

## 1.2.0 (2026-12-09)

### Features Added

- Published feature
`,
			expectError: false,
		},
		{
			name: "Rejects duplicate version already present in tagged history",
			initialContent: `# Release History

## 1.2.0 (2026-12-09)

### Features Added

- Previous feature
`,
			newVersion:    "1.2.0",
			taggedVersion: "1.2.0",
			tagCommitTime: time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
			expectError:   true,
		},
		{
			name: "Rejects version duplicating an older historical entry",
			initialContent: `# Release History

## 1.3.0 (Current)

### Features Added

- New feature

## 1.2.0 (2026-12-09)

### Features Added

- Previous feature
`,
			newVersion:  "1.2.0",
			expectError: true,
		},
		{
			name: "No version entry",
			initialContent: `# Release History

No versions yet.
`,
			newVersion:  "1.0.0",
			expectError: true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			origFetch := fetchGitHubReleaseDate
			t.Cleanup(func() { fetchGitHubReleaseDate = origFetch })
			fetchGitHubReleaseDate = func(tagName string) (string, error) {
				if tc.githubReleaseDate != "" {
					return tc.githubReleaseDate, nil
				}
				return "", os.ErrNotExist
			}

			rootDir := t.TempDir()
			gitRepo, err := git.PlainInit(rootDir, false)
			require.NoError(t, err)

			modulePath := filepath.Join(rootDir, "sdk", "resourcemanager", "foo", "armfoo")
			require.NoError(t, os.MkdirAll(modulePath, 0755))

			changelogPath := filepath.Join(modulePath, "CHANGELOG.md")
			require.NoError(t, os.WriteFile(changelogPath, []byte(tc.initialContent), 0644))

			if tc.taggedVersion != "" {
				wt, err := gitRepo.Worktree()
				require.NoError(t, err)
				_, err = wt.Add(filepath.ToSlash(filepath.Join("sdk", "resourcemanager", "foo", "armfoo", "CHANGELOG.md")))
				require.NoError(t, err)
				commitHash, err := wt.Commit("release "+tc.taggedVersion, &git.CommitOptions{
					Author: &object.Signature{
						Name:  "Test",
						Email: "test@example.com",
						When:  tc.tagCommitTime,
					},
					Committer: &object.Signature{
						Name:  "Test",
						Email: "test@example.com",
						When:  tc.tagCommitTime,
					},
				})
				require.NoError(t, err)
				_, err = gitRepo.CreateTag("sdk/resourcemanager/foo/armfoo/v"+tc.taggedVersion, commitHash, nil)
				require.NoError(t, err)
			}

			sdkRepo, err := repo.OpenSDKRepository(rootDir)
			require.NoError(t, err)

			version, err := semver.NewVersion(tc.newVersion)
			require.NoError(t, err)

			err = UpdateLatestChangelogVersion(modulePath, version, sdkRepo)

			if tc.expectError {
				require.Error(t, err)
			} else {
				require.NoError(t, err)

				updatedContent, err := os.ReadFile(changelogPath)
				require.NoError(t, err)

				require.Equal(t, tc.expectedContent, string(updatedContent))
			}
		})
	}
}

func TestCreateNewChangelog(t *testing.T) {
	t.Run("with testdata/_metadata.json", func(t *testing.T) {
		rootDir := t.TempDir()
		_, err := git.PlainInit(rootDir, false)
		require.NoError(t, err)

		sdkRepo, err := repo.OpenSDKRepository(rootDir)
		require.NoError(t, err)

		modulePath := filepath.Join(rootDir, "sdk", "resourcemanager", "compute", "armcompute")
		testdataDir := filepath.Join(modulePath, "testdata")
		require.NoError(t, os.MkdirAll(testdataDir, 0755))
		require.NoError(t, os.WriteFile(
			filepath.Join(testdataDir, "_metadata.json"),
			[]byte(`{"apiVersions":{"Compute":"2026-03-01","Disk":"2026-03-02","Gallery":"2025-12-03"}}`),
			0644,
		))

		require.NoError(t, CreateNewChangelog(modulePath, sdkRepo, "0.1.0"))

		actual, err := os.ReadFile(filepath.Join(modulePath, "CHANGELOG.md"))
		require.NoError(t, err)

		expected := "# Release History\n\n## 0.1.0 (Current)\n### Features Added\n\n- Package API versions: Compute to `2026-03-01`, Disk to `2026-03-02`, and Gallery to `2025-12-03`.\n\n### Other Changes\n\nThe package of `github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armcompute` is using our [next generation design principles](https://azure.github.io/azure-sdk/general_introduction.html).\n\nTo learn more, please refer to our documentation [Quick Start](https://aka.ms/azsdk/go/mgmt)."
		require.Equal(t, expected, string(actual))
	})

	t.Run("without testdata/_metadata.json", func(t *testing.T) {
		rootDir := t.TempDir()
		_, err := git.PlainInit(rootDir, false)
		require.NoError(t, err)

		sdkRepo, err := repo.OpenSDKRepository(rootDir)
		require.NoError(t, err)

		modulePath := filepath.Join(rootDir, "sdk", "resourcemanager", "foo", "armfoo")
		require.NoError(t, os.MkdirAll(modulePath, 0755))

		require.NoError(t, CreateNewChangelog(modulePath, sdkRepo, "0.1.0"))

		actual, err := os.ReadFile(filepath.Join(modulePath, "CHANGELOG.md"))
		require.NoError(t, err)

		expected := "# Release History\n\n## 0.1.0 (Current)\n### Other Changes\n\nThe package of `github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/foo/armfoo` is using our [next generation design principles](https://azure.github.io/azure-sdk/general_introduction.html).\n\nTo learn more, please refer to our documentation [Quick Start](https://aka.ms/azsdk/go/mgmt)."
		require.Equal(t, expected, string(actual))
	})
}

func TestAddChangelogToFileWithReplacement(t *testing.T) {
	cl := &Changelog{
		APIVersions: map[string]string{
			"Compute": "2026-03-01",
		},
	}

	testCases := []struct {
		name              string
		initialContent    string
		version           string
		taggedVersion     string
		tagCommitTime     time.Time
		githubReleaseDate string
		expectedContent   string
		expectError       bool
	}{
		{
			name: "replaces existing Current entry with different version",
			initialContent: `# Release History

## 1.2.1-beta.1 (Current)

### Features Added

### Breaking Changes

### Bugs Fixed

### Other Changes

## 1.2.0 (2026-12-09)

### Features Added

- Previous feature
`,
			version: "1.3.0",
			expectedContent: `# Release History

## 1.3.0 (Current)
### Features Added

- Package API version: Compute to ` + "`2026-03-01`" + `.


## 1.2.0 (2026-12-09)

### Features Added

- Previous feature
`,
		},
		{
			name: "replaces existing Current entry with same version",
			initialContent: `# Release History

## 1.3.0 (Current)

### Features Added

- Old notes

## 1.2.0 (2026-12-09)

### Features Added

- Previous feature
`,
			version: "1.3.0",
			expectedContent: `# Release History

## 1.3.0 (Current)
### Features Added

- Package API version: Compute to ` + "`2026-03-01`" + `.


## 1.2.0 (2026-12-09)

### Features Added

- Previous feature
`,
		},
		{
			name: "prepends Current entry without replacing dated historical entries",
			initialContent: `# Release History

## 1.0.0-beta.1 (2026-01-01)

### Features Added

- Initial beta
`,
			version: "1.0.0",
			expectedContent: `# Release History

## 1.0.0 (Current)
### Features Added

- Package API version: Compute to ` + "`2026-03-01`" + `.


## 1.0.0-beta.1 (2026-01-01)

### Features Added

- Initial beta
`,
		},
		{
			name: "preserves and dates published Current entry when post-release PR is pending (GitHub Release date)",
			initialContent: `# Release History

## 1.2.0 (Current)

### Features Added

- Published feature in 1.2.0

## 1.1.0 (2026-11-01)

### Features Added

- Earlier release
`,
			version:           "1.3.0",
			taggedVersion:     "1.2.0",
			tagCommitTime:     time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
			githubReleaseDate: "2026-12-09",
			expectedContent: `# Release History

## 1.3.0 (Current)
### Features Added

- Package API version: Compute to ` + "`2026-03-01`" + `.


## 1.2.0 (2026-12-09)

### Features Added

- Published feature in 1.2.0

## 1.1.0 (2026-11-01)

### Features Added

- Earlier release
`,
		},
		{
			name: "replaces untagged dated entry for the same version when regenerating an existing AutoPR",
			initialContent: `# Release History

## 1.3.0 (2026-12-20)

### Features Added

- Stale AutoPR notes

## 1.2.0 (2026-11-01)

### Features Added

- Earlier release
`,
			version: "1.3.0",
			expectedContent: `# Release History

## 1.3.0 (Current)
### Features Added

- Package API version: Compute to ` + "`2026-03-01`" + `.


## 1.2.0 (2026-11-01)

### Features Added

- Earlier release
`,
		},
		{
			name: "preserves and dates published Current entry using local tag date fallback",
			initialContent: `# Release History

## 1.2.0 (Current)

### Features Added

- Published feature in 1.2.0

## 1.1.0 (2026-11-01)

### Features Added

- Earlier release
`,
			version:       "1.3.0",
			taggedVersion: "1.2.0",
			tagCommitTime: time.Date(2026, 12, 9, 15, 30, 0, 0, time.UTC),
			expectedContent: `# Release History

## 1.3.0 (Current)
### Features Added

- Package API version: Compute to ` + "`2026-03-01`" + `.


## 1.2.0 (2026-12-09)

### Features Added

- Published feature in 1.2.0

## 1.1.0 (2026-11-01)

### Features Added

- Earlier release
`,
		},
		{
			name: "rejects reusing an already-tagged version",
			initialContent: `# Release History

## 1.2.0 (2026-12-09)

### Features Added

- Published feature in 1.2.0
`,
			version:       "1.2.0",
			taggedVersion: "1.2.0",
			tagCommitTime: time.Date(2026, 12, 9, 15, 30, 0, 0, time.UTC),
			expectError:   true,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			origFetch := fetchGitHubReleaseDate
			t.Cleanup(func() { fetchGitHubReleaseDate = origFetch })
			fetchGitHubReleaseDate = func(tagName string) (string, error) {
				if tc.githubReleaseDate != "" {
					return tc.githubReleaseDate, nil
				}
				return "", os.ErrNotExist
			}

			rootDir := t.TempDir()
			gitRepo, err := git.PlainInit(rootDir, false)
			require.NoError(t, err)

			modulePath := filepath.Join(rootDir, "sdk", "resourcemanager", "foo", "armfoo")
			require.NoError(t, os.MkdirAll(modulePath, 0755))

			changelogPath := filepath.Join(modulePath, "CHANGELOG.md")
			require.NoError(t, os.WriteFile(changelogPath, []byte(tc.initialContent), 0644))

			if tc.taggedVersion != "" {
				wt, err := gitRepo.Worktree()
				require.NoError(t, err)
				_, err = wt.Add(filepath.ToSlash(filepath.Join("sdk", "resourcemanager", "foo", "armfoo", "CHANGELOG.md")))
				require.NoError(t, err)
				commitHash, err := wt.Commit("release "+tc.taggedVersion, &git.CommitOptions{
					Author: &object.Signature{
						Name:  "Test",
						Email: "test@example.com",
						When:  tc.tagCommitTime,
					},
					Committer: &object.Signature{
						Name:  "Test",
						Email: "test@example.com",
						When:  tc.tagCommitTime,
					},
				})
				require.NoError(t, err)
				_, err = gitRepo.CreateTag("sdk/resourcemanager/foo/armfoo/v"+tc.taggedVersion, commitHash, nil)
				require.NoError(t, err)
			}

			sdkRepo, err := repo.OpenSDKRepository(rootDir)
			require.NoError(t, err)

			ver, err := semver.NewVersion(tc.version)
			require.NoError(t, err)

			_, err = AddChangelogToFileWithReplacement(cl, ver, modulePath, sdkRepo)
			if tc.expectError {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			actual, err := os.ReadFile(changelogPath)
			require.NoError(t, err)
			require.Equal(t, tc.expectedContent, string(actual))
		})
	}
}
