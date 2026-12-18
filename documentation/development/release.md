# Releasing Packages

After going through a minimal architects board review and preparing your package for release, verify you are ready for release by following the "Release Checklist", and finally release your package by following the "Release Process"

## Release Checklist

- [] Verify there are no replace directives in the go.mod file
- [] Verify the package has a LICENSE file
- [] Verify documentation is present and accurate for all public methods and types. You can start the `godoc` server by running `godoc -http=:6060` from the module home and navigating to `localhost:6060` in the browser.
- [] Verify there are no broken links
- [] Verify all links are non-localized (no "en-us" in links)
- [] Check the package manager link goes to the correct package
- [] Verify Samples
- [] Verify samples are visible in the [sample browser](https://docs.microsoft.com/samples/browse/)
- [] Verify release notes follow [general guidelines](https://azure.github.io/azure-sdk/policies_releasenotes.html)
- [] Verify troubleshooting section of README contains information about how to enable logging
- [] Verify CHANGELOG follows [current guidance](https://azure.github.io/azure-sdk/policies_releases.html#changelog-guidance)
- [] Verify all champion scenarios have a getting started scenario

## Release Process

1. Complete all steps of the Release Checklist shown above
2. Mark the package as 'in-release' by running the `./eng/common/scripts/Prepare-Release.ps1` script and following the prompts. The script may update the version and/or `CHANGELOG.md` of the package. If changes are made, these changes need to be committed and merged before continuing with the release process.
3. Run the pipeline from the `internal` Azure Devops. This will require you to approve the release after both the live and recorded test pipelines pass.
4. Validate the package was released properly by running `go get <your-package>@<your-version>` (ie. `go get github.com/Azure/azure-sdk-for-go/sdk/azcore@v0.20.0`) and validating that pkg.go.dev has updated with the latest version.

## API Review Hub

Obtain package-name approval and any required API review approval before releasing. The internal release pipeline checks approval before creating the tag.

Repository registration and authorization of the **ADO to ARH Service Connection** are required; forks also need the GitHub Apps described in the [onboarding guide](https://github.com/Azure/azure-sdk-tools/wiki/API-Review-Hub-Onboarding).

API Review Hub bundles and release checks use `eng/tools/apigen` and the Go version pinned in `eng/tools/apigen-go-version.txt`. The Hub build uses `languageToolsRef`; its apigen source and Go-version file must match the target commit or review generation fails. Set `languageToolsRef` to a matching branch or tag when reviewing a release branch.

For client SDKs requiring API review, the release pipeline regenerates the bundle and supplies its API hash to the approval check. The CLI can also fall back to existing APIView approval. APIView revisions are still created during analysis, but approval is enforced by the release gate.

After confirming the release tag, the internal pipeline records SDK releases in API Review Hub with the same API hash. For packages exempt from the approval check or released with an authorized approval bypass, it generates the hash after tagging. Engineering tools are excluded. If recording fails, the package may already be published; repair the Hub record using the released commit and package metadata rather than republishing.

To retry recording, regenerate the hash from the tagged commit using the pinned Go version and `eng/scripts/Build-GoPackageApiReviewHash.ps1`, then run `azsdk package mark-released --language go --package-name <name> --package-version <version> --api-hash <hash> --output json` with Hub access. Confirm that the Hub result reports the release and the expected hash.
