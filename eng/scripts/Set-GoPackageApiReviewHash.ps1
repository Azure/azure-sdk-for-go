# Copyright (c) Microsoft Corporation. All rights reserved.
# Licensed under the MIT License.

[CmdletBinding()]
param(
  [Parameter(Mandatory = $true)]
  [string] $PackageInfoFile,
  [Parameter(Mandatory = $true)]
  [string] $SourceRoot,
  [Parameter(Mandatory = $true)]
  [string] $ApigenPath,
  [Parameter(Mandatory = $true)]
  [string] $OutputDirectory,
  [switch] $IncludeReviewExempt
)

Set-StrictMode -Version 3
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot GoApiReviewPolicy.ps1)

$packageInfo = Get-Content -LiteralPath $PackageInfoFile -Raw | ConvertFrom-Json -ErrorAction Stop
foreach ($field in @('Name', 'Version', 'ReleaseStatus')) {
  if (-not $packageInfo.PSObject.Properties[$field] -or
      [string]::IsNullOrWhiteSpace([string] $packageInfo.$field)) {
    throw "Package-info file $PackageInfoFile must contain a non-empty $field."
  }
}
if ($packageInfo.ReleaseStatus -eq 'Unreleased') {
  throw "Package $($packageInfo.Name) is not marked for release."
}
if (-not (Test-GoApiReviewRequired $packageInfo) -and -not $IncludeReviewExempt) {
  Write-Host "API review is not required for $($packageInfo.Name)."
  return
}

$bundle = & (Join-Path $PSScriptRoot 'Export-GoApiReviewBundle.ps1') `
  -SourceRoot $SourceRoot -PackageName $packageInfo.Name `
  -OutputDirectory $OutputDirectory -ApigenPath $ApigenPath
if ($bundle.PackageVersion -cne $packageInfo.Version) {
  throw "Package-info version $($packageInfo.Version) does not match source version $($bundle.PackageVersion) for $($packageInfo.Name)."
}

$packageInfo | Add-Member -NotePropertyName ApiHash -NotePropertyValue $bundle.ApiHash -Force
$packageInfo | ConvertTo-Json -Depth 100 | Set-Content -LiteralPath $PackageInfoFile -Encoding utf8
Write-Host "Prepared API hash $($bundle.ApiHash) for $($packageInfo.Name) $($packageInfo.Version)."
