<#
.SYNOPSIS
Bumps up package versions after release

.PARAMETER ModulePath
The full module path for a package '/sdk/<module>' or `/sdk/<group>/<module>`

.PARAMETER NewVersionString
New version string to use. Must follow SemVer conventions.

.DESCRIPTION
This script bumps up package versions following conventions defined at https://github.com/Azure/azure-sdk/blob/main/docs/policies/releases.md#incrementing-after-release-go
#>

[CmdletBinding()]
Param (
  [Parameter(Mandatory=$True)]
  [string] $ModulePath,
  [string] $NewVersionString,
  [string] $ReleaseDate,
  [boolean] $ReplaceLatestEntryTitle=$false
 )

. (Join-Path $PSScriptRoot ".." common scripts common.ps1)

$CHANGELOG_CURRENT_STATUS = "(Current)"

$moduleProperties = Get-PkgProperties -PackageName $ModulePath

if (!$moduleProperties)
{
  Write-Error "Could not find properties for module $ModulePath!"
  exit 1
}

$releasedVersion = $moduleProperties.Version
$incrementVersion = !$NewVersionString

if ($incrementVersion) {
  $semVer = [AzureEngSemanticVersion]::ParseVersionString($releasedVersion)
  if (!$semVer) {
    LogError "Could not parse existing version $releasedVersion"
    exit 1
  }

  $semVer.IncrementAndSetToPrerelease('Patch')
}
else {
  $semVer = [AzureEngSemanticVersion]::ParseVersionString($NewVersionString)
  if (!$semVer) {
    LogError "Could not parse given version $NewVersionString"
    exit 1
  }
}

Write-Verbose "New Version: $semVer"

# Update version in version file.
$versionFileContent = Get-Content -Path $moduleProperties.VersionFile -Raw
$newVersionFileContent = $versionFileContent -replace [regex]::Escape($releasedVersion), $semVer.ToString()
$newVersionFileContent | Set-Content -Path $moduleProperties.VersionFile -NoNewline

$updateExisting = !$incrementVersion

if ($ReplaceLatestEntryTitle) {
  $updateExisting = $ReplaceLatestEntryTitle
}

if ($incrementVersion) {
  $publishDate = if ($ReleaseDate) {
    try {
      ([DateTime]$ReleaseDate).ToString($CHANGELOG_DATE_FORMAT)
    }
    catch {
      LogError "Invalid 'ReleaseDate' [$ReleaseDate]. Please use a valid date in the format '$CHANGELOG_DATE_FORMAT'."
      exit 1
    }
  }
  else {
    Get-Date -Format $CHANGELOG_DATE_FORMAT
  }

  # Stamp the released entry's (Current) status with the actual publish date before adding the next (Current) entry.
  $changeLogEntries = Get-ChangeLogEntries -ChangeLogLocation $moduleProperties.ChangeLogPath
  if ($changeLogEntries -and $changeLogEntries.Contains($releasedVersion) -and ($changeLogEntries[$releasedVersion].ReleaseStatus -ieq $CHANGELOG_CURRENT_STATUS)) {
    $changeLogEntries[$releasedVersion].ReleaseStatus = "($publishDate)"
    $changeLogEntries[$releasedVersion].ReleaseTitle = "$($changeLogEntries.InitialAtxHeader)# $releasedVersion ($publishDate)"
    Set-ChangeLogContent -ChangeLogLocation $moduleProperties.ChangeLogPath -ChangeLogEntries $changeLogEntries
  }

  $nextVersion = $semVer.ToString()
  $existingCurrent = $null
  if ($changeLogEntries) {
    $existingCurrent = $changeLogEntries.Values | Where-Object { $_.ReleaseStatus -ieq $CHANGELOG_CURRENT_STATUS } | Select-Object -First 1
  }

  if ($existingCurrent) {
    # Reuse the existing (Current) entry rather than adding a duplicate one.
    if (($existingCurrent.ReleaseVersion -ne $nextVersion) -and (-not $changeLogEntries.Contains($nextVersion))) {
      $existingVersion = $existingCurrent.ReleaseVersion
      $existingCurrent.ReleaseVersion = $nextVersion
      $existingCurrent.ReleaseTitle = "$($changeLogEntries.InitialAtxHeader)# $nextVersion $CHANGELOG_CURRENT_STATUS"
      $changeLogEntries.Remove($existingVersion)
      $changeLogEntries.Insert(0, $nextVersion, $existingCurrent)
      Set-ChangeLogContent -ChangeLogLocation $moduleProperties.ChangeLogPath -ChangeLogEntries $changeLogEntries
    }
  }
  else {
    # Add the next version entry (do not pass -ReleaseDate when -Unreleased is true).
    $LASTEXITCODE = 0
    & "${RepoRoot}/eng/common/scripts/Update-ChangeLog.ps1" `
      -Version $nextVersion `
      -ChangelogPath $moduleProperties.ChangeLogPath `
      -Unreleased $true `
      -ReplaceLatestEntryTitle $updateExisting

    if ($LASTEXITCODE -ne 0) {
      exit $LASTEXITCODE
    }

    # Ensure the newly added next-version entry uses the (Current) marker.
    $updatedEntries = Get-ChangeLogEntries -ChangeLogLocation $moduleProperties.ChangeLogPath
    if ($updatedEntries -and $updatedEntries.Contains($nextVersion) -and ($updatedEntries[$nextVersion].ReleaseStatus -ieq $CHANGELOG_UNRELEASED_STATUS)) {
      $updatedEntries[$nextVersion].ReleaseStatus = $CHANGELOG_CURRENT_STATUS
      $updatedEntries[$nextVersion].ReleaseTitle = "$($updatedEntries.InitialAtxHeader)# $nextVersion $CHANGELOG_CURRENT_STATUS"
      Set-ChangeLogContent -ChangeLogLocation $moduleProperties.ChangeLogPath -ChangeLogEntries $updatedEntries
    }
  }
}
else {
  $LASTEXITCODE = 0
  & "${RepoRoot}/eng/common/scripts/Update-ChangeLog.ps1" `
    -Version $semVer.ToString() `
    -ChangelogPath $moduleProperties.ChangeLogPath `
    -Unreleased $false `
    -ReplaceLatestEntryTitle $updateExisting `
    -ReleaseDate $ReleaseDate

  if ($LASTEXITCODE -ne 0) {
    exit $LASTEXITCODE
  }
}

exit 0
