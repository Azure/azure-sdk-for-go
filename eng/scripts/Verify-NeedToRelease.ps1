param (
  $PackageName,
  $ServiceDirectory,
  $repoId
)

. (Join-Path $PSScriptRoot .. common scripts common.ps1)
. (Join-Path $PSScriptRoot .. common scripts Helpers PSModule-Helpers.ps1)
InstallAndImport-ModuleIfNotInstalled "powershell-yaml" "0.4.7"

$apiUrl = "https://api.github.com/repos/$repoId"
Write-Host "Using API URL $apiUrl"

# VERIFY CHANGELOG
$PackageProp = Get-PkgProperties -PackageName $PackageName -ServiceDirectory $ServiceDirectory
if (!$PackageProp -or !$PackageProp.ChangeLogPath -or !(Test-Path $PackageProp.ChangeLogPath))
{
  Write-Host "Changelog does not exist for package: $PackageName."
  Write-Output "##vso[task.setvariable variable=NeedToRelease;isOutput=true]false"
  return
}

$changeLogStatus = [PSCustomObject]@{
  IsValid = $false
  Message = ""
}
$isValidForRelease = Confirm-ChangeLogEntry `
  -ChangeLogLocation $PackageProp.ChangeLogPath `
  -VersionString $PackageProp.Version `
  -ForRelease $true `
  -ChangeLogStatus $changeLogStatus `
  -SuppressErrors $true

if (!$isValidForRelease)
{
  Write-Host "Changelog is not ready for release for package: $PackageName, version: $($PackageProp.Version). $($changeLogStatus.Message)"
  Write-Output "##vso[task.setvariable variable=NeedToRelease;isOutput=true]false"
  return
}

# VERIFY TAG
$existingTags = GetExistingTags($apiUrl)
if ($existingTags -contains "$($PackageProp.Name)/v$($PackageProp.Version)")
{
  Write-Host "Package: $PackageName, version: $($PackageProp.Version) has already released."
  Write-Output "##vso[task.setvariable variable=NeedToRelease;isOutput=true]false"
}
else
{
  Write-Host "Package: $PackageName, version: $($PackageProp.Version) need to release."
  Write-Output "##vso[task.setvariable variable=NeedToRelease;isOutput=true]true"
}
