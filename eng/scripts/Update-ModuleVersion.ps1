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
  [string] $RepoId = "Azure/azure-sdk-for-go"
)

. (Join-Path $PSScriptRoot ".." common scripts common.ps1)

$CHANGELOG_CURRENT_STATUS = "(Current)"

function Get-ReleasePublishDate {
  param (
    [Parameter(Mandatory = $true)]
    [string] $RepoId,
    [Parameter(Mandatory = $true)]
    [string] $ReleaseTag
  )

  $uri = "https://api.github.com/repos/$RepoId/releases/tags/$ReleaseTag"
  $headers = @{
    "Accept" = "application/vnd.github+json"
  }
  if ($env:GH_TOKEN) {
    $headers["Authorization"] = "Bearer $($env:GH_TOKEN)"
  }

  try {
    $release = Invoke-RestMethod -Method GET -Uri $uri -Headers $headers -MaximumRetryCount 3 -RetryIntervalSec 5
    if ($release -and $release.published_at) {
      return ([DateTimeOffset]$release.published_at).ToUniversalTime().ToString($CHANGELOG_DATE_FORMAT, [System.Globalization.CultureInfo]::InvariantCulture)
    }
    LogWarning "GitHub Release for tag '$ReleaseTag' in '$RepoId' did not include 'published_at'; falling back to current UTC date."
  }
  catch {
    LogWarning "Failed to read GitHub Release 'published_at' for tag '$ReleaseTag' in '$RepoId': $($_.Exception.Message). Falling back to current UTC date."
  }

  return (Get-Date).ToUniversalTime().ToString($CHANGELOG_DATE_FORMAT, [System.Globalization.CultureInfo]::InvariantCulture)
}

function New-CurrentChangeLogEntry {
  param (
    [Parameter(Mandatory = $true)]
    [string] $Version,
    [string] $InitialAtxHeader = "#"
  )

  $content = @("")
  $sectionsAtxHeader = $InitialAtxHeader + "##"
  foreach ($recommendedHeader in $RecommendedSectionHeaders) {
    $content += "$sectionsAtxHeader $recommendedHeader"
    $content += ""
  }

  return [pscustomobject]@{
    ReleaseVersion = $Version
    ReleaseStatus  = $CHANGELOG_CURRENT_STATUS
    ReleaseTitle   = "$($InitialAtxHeader)# $Version $CHANGELOG_CURRENT_STATUS"
    ReleaseContent = $content
  }
}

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

$nextVersion = $semVer.ToString()
Write-Verbose "New Version: $nextVersion"

# Update version in version file.
$versionFileContent = Get-Content -Path $moduleProperties.VersionFile -Raw
$newVersionFileContent = $versionFileContent -replace [regex]::Escape($releasedVersion), $nextVersion
$newVersionFileContent | Set-Content -Path $moduleProperties.VersionFile -NoNewline

$changeLogEntries = Get-ChangeLogEntries -ChangeLogLocation $moduleProperties.ChangeLogPath
if (!$changeLogEntries) {
  LogError "Failed to read changelog at [$($moduleProperties.ChangeLogPath)]."
  exit 1
}

if ($incrementVersion) {
  # Stamp the released entry's (Current) status with the GitHub Release published_at date.
  if ($changeLogEntries.Contains($releasedVersion) -and ($changeLogEntries[$releasedVersion].ReleaseStatus -ieq $CHANGELOG_CURRENT_STATUS)) {
    $releaseTag = "$($moduleProperties.Name)/v$releasedVersion"
    $publishDate = Get-ReleasePublishDate -RepoId $RepoId -ReleaseTag $releaseTag
    $changeLogEntries[$releasedVersion].ReleaseStatus = "($publishDate)"
    $changeLogEntries[$releasedVersion].ReleaseTitle = "$($changeLogEntries.InitialAtxHeader)# $releasedVersion ($publishDate)"
  }
}

$existingCurrent = $changeLogEntries.Values | Where-Object { $_.ReleaseStatus -ieq $CHANGELOG_CURRENT_STATUS } | Select-Object -First 1
if ($existingCurrent) {
  # Reuse the existing (Current) entry rather than adding a duplicate one.
  if (($existingCurrent.ReleaseVersion -ne $nextVersion) -and (-not $changeLogEntries.Contains($nextVersion))) {
    $existingVersion = $existingCurrent.ReleaseVersion
    $existingCurrent.ReleaseVersion = $nextVersion
    $existingCurrent.ReleaseTitle = "$($changeLogEntries.InitialAtxHeader)# $nextVersion $CHANGELOG_CURRENT_STATUS"
    $changeLogEntries.Remove($existingVersion)
    $changeLogEntries.Insert(0, $nextVersion, $existingCurrent)
  }
}
elseif (-not $changeLogEntries.Contains($nextVersion)) {
  $newEntry = New-CurrentChangeLogEntry -Version $nextVersion -InitialAtxHeader $changeLogEntries.InitialAtxHeader
  $changeLogEntries.Insert(0, $nextVersion, $newEntry)
}

Set-ChangeLogContent -ChangeLogLocation $moduleProperties.ChangeLogPath -ChangeLogEntries $changeLogEntries

exit 0
