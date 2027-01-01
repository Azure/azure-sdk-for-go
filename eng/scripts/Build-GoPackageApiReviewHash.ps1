# Copyright (c) Microsoft Corporation. All rights reserved.
# Licensed under the MIT License.

[CmdletBinding()]
param(
  [Parameter(Mandatory = $true)]
  [string] $PackageInfoFile,
  [Parameter(Mandatory = $true)]
  [string] $SourceRoot,
  [Parameter(Mandatory = $true)]
  [string] $WorkDirectory,
  [switch] $IncludeReviewExempt
)

Set-StrictMode -Version 3
$ErrorActionPreference = 'Stop'

New-Item -ItemType Directory -Path $WorkDirectory -Force | Out-Null
$executable = if ($IsWindows) { 'apigen.exe' } else { 'apigen' }
$apigen = Join-Path $WorkDirectory $executable
Push-Location (Join-Path $SourceRoot 'eng/tools/apigen')
try {
  & go build -mod=readonly -o $apigen .
  if ($LASTEXITCODE -ne 0) { throw 'Failed to build apigen.' }
}
finally { Pop-Location }
& (Join-Path $PSScriptRoot 'Set-GoPackageApiReviewHash.ps1') `
  -PackageInfoFile $PackageInfoFile -SourceRoot $SourceRoot -ApigenPath $apigen `
  -OutputDirectory (Join-Path $WorkDirectory 'bundle') -IncludeReviewExempt:$IncludeReviewExempt
