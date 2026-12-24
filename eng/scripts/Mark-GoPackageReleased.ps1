# Copyright (c) Microsoft Corporation. All rights reserved.
# Licensed under the MIT License.

[CmdletBinding()]
param(
  [Parameter(Mandatory = $true)]
  [string] $PackageInfoFile,
  [string] $AzSdkExePath = 'azsdk'
)

Set-StrictMode -Version 4
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot .. common scripts common.ps1)

$packageInfo = Get-Content -LiteralPath $PackageInfoFile -Raw | ConvertFrom-Json -ErrorAction Stop
foreach ($field in @('Name', 'Version', 'ApiHash')) {
  if (-not $packageInfo.PSObject.Properties[$field] -or
      [string]::IsNullOrWhiteSpace([string] $packageInfo.$field)) {
    throw "Package-info file $PackageInfoFile must contain a non-empty $field."
  }
}

$packageName = Get-FullPackageName -PackageInfo $packageInfo -UseColonSeparator
Confirm-AzSdkCliMinimumVersion $AzSdkExePath ([version] '0.6.38')
$arguments = @(
  'package', 'mark-released',
  '--language', $LanguageShort,
  '--package-name', $packageName,
  '--package-version', $packageInfo.Version,
  '--api-hash', $packageInfo.ApiHash,
  '--output', 'json'
)
Write-Host "Marking package released: language=$LanguageShort, package=$packageName, version=$($packageInfo.Version), apiHash=$($packageInfo.ApiHash)"
$result = Invoke-AzSdkCliCommand $AzSdkExePath $arguments -ParseJsonResponse
$response = $result.ParsedResponse
if ($null -eq $response) {
  throw "Mark released returned no valid response (azsdk exit code $($result.ExitCode)): $($result.ParseError) stdout: $($result.Stdout) stderr: $($result.Stderr)"
}
foreach ($backend in @('api_review_hub', 'api_view')) {
  if ($response.PSObject.Properties[$backend] -and $null -ne $response.$backend) {
    Write-Host "${backend}: $($response.$backend | ConvertTo-Json -Compress -Depth 20)"
  }
}
if ($result.ExitCode -ne 0 -or $response.operation_status -ne 'Succeeded') {
  throw "Mark released failed (azsdk exit code $($result.ExitCode)): $($result.Output)"
}
if (-not $response.PSObject.Properties['api_review_hub'] -or
    $null -eq $response.api_review_hub -or
    -not $response.api_review_hub.PSObject.Properties['isReleased'] -or
    $response.api_review_hub.isReleased -isnot [bool] -or
    -not $response.api_review_hub.isReleased -or
    -not $response.api_review_hub.PSObject.Properties['releasedApiHash'] -or
    $response.api_review_hub.releasedApiHash -cne $packageInfo.ApiHash) {
  throw "API Review Hub did not confirm release of $packageName $($packageInfo.Version) with API hash $($packageInfo.ApiHash)."
}
