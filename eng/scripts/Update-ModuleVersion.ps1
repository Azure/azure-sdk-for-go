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
  [string] $NewVersionString
)

. (Join-Path $PSScriptRoot ".." common scripts common.ps1)

$CHANGELOG_CURRENT_STATUS = "(Current)"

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
  # Stamp the released entry's (Current) status with the actual publish date.
  $publishDate = Get-Date -Format $CHANGELOG_DATE_FORMAT
  if ($changeLogEntries.Contains($releasedVersion) -and ($changeLogEntries[$releasedVersion].ReleaseStatus -ieq $CHANGELOG_CURRENT_STATUS)) {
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
