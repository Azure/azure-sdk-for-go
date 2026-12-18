<#
.SYNOPSIS
Checks Go package approval before release.

.DESCRIPTION
Requires API approval for stable versions. Prerelease versions may proceed with package-name approval while API review is pending.

.PARAMETER PackageInfoFiles
Package-info JSON files containing the package name and version.

.PARAMETER AzSdkExePath
The path to the azsdk executable.

.PARAMETER RequireApiHash
Require an API hash for packages subject to API review.
#>
[CmdletBinding()]
param (
    [Parameter(Mandatory = $true)]
    [ValidateNotNullOrEmpty()]
    [array] $PackageInfoFiles,

    [ValidateNotNullOrEmpty()]
    [string] $AzSdkExePath = "azsdk",

    [switch] $RequireApiHash
)

Set-StrictMode -Version 4
$ErrorActionPreference = "Stop"

. (Join-Path $PSScriptRoot .. common scripts common.ps1)
. (Join-Path $PSScriptRoot GoApiReviewPolicy.ps1)

if ([string]::IsNullOrWhiteSpace($LanguageShort) -or $LanguageShort -eq "Unknown") {
    throw "SDK language settings were not loaded."
}

$packageInfoPaths = @($PackageInfoFiles | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
if ($packageInfoPaths.Count -eq 0) {
    throw "At least one package-info file is required."
}

$cliVersionConfirmed = $false
$failures = @()
foreach ($packageInfoFile in $packageInfoPaths) {
    try {
        if (-not (Test-Path $packageInfoFile -PathType Leaf)) {
            throw "Package-info file does not exist."
        }

        $packageInfo = Get-Content $packageInfoFile -Raw | ConvertFrom-Json -ErrorAction Stop
        $packageName = if ($packageInfo.PSObject.Properties["Name"]) { [string] $packageInfo.Name } else { "" }
        $packageVersion = if ($packageInfo.PSObject.Properties["Version"]) { [string] $packageInfo.Version } else { "" }
        $releaseStatus = if ($packageInfo.PSObject.Properties["ReleaseStatus"]) { [string] $packageInfo.ReleaseStatus } else { "" }
        $apiHash = if ($packageInfo.PSObject.Properties["ApiHash"]) { [string] $packageInfo.ApiHash } else { "" }

        if ([string]::IsNullOrWhiteSpace($packageName)) {
            throw "Package-info file does not contain a package Name."
        }
        if ([string]::IsNullOrWhiteSpace($packageVersion)) {
            throw "Package-info file does not contain a package Version."
        }
        $requiresApiReview = Test-GoApiReviewRequired $packageInfo
        $version = [AzureEngSemanticVersion]::ParseVersionString($packageVersion)
        if ($null -eq $version) {
            throw "Package version '$packageVersion' is not a valid semantic version."
        }
        if (-not $requiresApiReview) {
            Write-Host "API review is not required for $packageName $packageVersion."
            continue
        }
        if ($RequireApiHash -and $apiHash -cnotmatch '^[0-9a-f]{64}$') {
            throw "Package-info file does not contain a valid API hash."
        }
        if (-not $cliVersionConfirmed) {
            Confirm-AzSdkCliMinimumVersion $AzSdkExePath ([version] "0.6.55")
            $cliVersionConfirmed = $true
        }

        $fullPackageName = Get-FullPackageName -PackageInfo $packageInfo -UseColonSeparator
        $arguments = @(
            "package",
            "get-approval-status",
            "--language", $LanguageShort,
            "--package-name", $fullPackageName,
            "--package-version", $packageVersion,
            "--output", "json"
        )
        if (-not [string]::IsNullOrWhiteSpace($apiHash)) {
            $arguments += @("--api-hash", $apiHash)
        }
        $hashDescription = if ($apiHash) { $apiHash } else { "not provided" }
        Write-Host "Checking package approval: language=$LanguageShort, package=$packageName, version=$packageVersion, apiHash=$hashDescription"

        try {
            $commandResult = Invoke-AzSdkCliCommand $AzSdkExePath $arguments -ParseJsonResponse
            $response = $commandResult.ParsedResponse
            if ($null -eq $response) {
                throw "Package approval check returned malformed JSON (azsdk exit code $($commandResult.ExitCode)): $($commandResult.ParseError) stdout: $($commandResult.Stdout) stderr: $($commandResult.Stderr)"
            }
            $responseError = if ($response.PSObject.Properties["response_error"]) {
                [string] $response.response_error
            } else {
                ""
            }
            if ([string]::IsNullOrWhiteSpace($responseError) -and
                $response.PSObject.Properties["response_errors"]) {
                $responseError = @($response.response_errors | Where-Object { -not [string]::IsNullOrWhiteSpace($_) }) -join "; "
            }
            if (-not $response.PSObject.Properties["result"] -or
                $null -eq $response.result -or
                -not $response.result.PSObject.Properties["isApproved"] -or
                $response.result.isApproved -isnot [bool]) {
                throw "Package approval check returned an invalid response (azsdk exit code $($commandResult.ExitCode)): $responseError"
            }
            $operationStatus = if ($response.PSObject.Properties["operation_status"]) {
                [string] $response.operation_status
            } else {
                ""
            }
            $reason = if ($response.result.PSObject.Properties["reason"]) { [string] $response.result.reason } else { "" }
            $hub = if ($response.result.PSObject.Properties["reviewHub"]) { $response.result.reviewHub } else { $null }
            $apiView = if ($response.result.PSObject.Properties["apiView"]) { $response.result.apiView } else { $null }
            $hubResponded = $null -ne $hub -and $hub.PSObject.Properties["statusCode"] -and
                $hub.statusCode -is [long] -and $hub.statusCode -ge 200 -and $hub.statusCode -lt 300 -and
                $hub.PSObject.Properties["isPackageNameApproved"] -and $hub.isPackageNameApproved -is [bool]
            $apiViewResponded = $null -ne $apiView -and $apiView.PSObject.Properties["statusCode"] -and
                $apiView.statusCode -is [long] -and
                (($apiView.statusCode -ge 200 -and $apiView.statusCode -lt 300) -or
                    ($apiView.statusCode -eq 404 -and $apiView.PSObject.Properties["reason"] -and $apiView.reason -eq "reviewNotFound")) -and
                $apiView.PSObject.Properties["packageNameApproved"] -and $apiView.packageNameApproved -is [bool]
            $expectedDenial = $commandResult.ExitCode -eq 1 -and -not $response.result.isApproved -and
                (($operationStatus -eq "Succeeded" -and [string]::IsNullOrWhiteSpace($responseError)) -or
                    ($operationStatus -eq "Failed" -and $reason -notin @("", "queryFailed", "invalidResponse") -and
                        ($hubResponded -or $apiViewResponded)))

            if (-not ($commandResult.ExitCode -eq 0 -and $operationStatus -eq "Succeeded") -and -not $expectedDenial) {
                $failureMessage = if (-not [string]::IsNullOrWhiteSpace($responseError)) {
                    $responseError
                } else {
                    "azsdk exited with code $($commandResult.ExitCode)."
                }
                throw "Package approval check failed: $failureMessage"
            }
        }
        catch {
            if ($releaseStatus -eq "Unreleased") {
                Write-Host "$packageName $packageVersion is not marked for release. Ignoring approval check failure: $($_.Exception.Message)"
                continue
            }
            throw
        }

        if ($response.result.isApproved) {
            Write-Host "Package $packageName $packageVersion is approved."
            continue
        }

        if ($releaseStatus -eq "Unreleased") {
            Write-Host "$packageName $packageVersion is not marked for release. Ignoring approval check failure."
            continue
        }

        $apiViewNameApproved = $response.result.PSObject.Properties["apiView"] -and
            $null -ne $response.result.apiView -and
            $response.result.apiView.PSObject.Properties["packageNameApproved"] -and
            $response.result.apiView.packageNameApproved -is [bool] -and
            $response.result.apiView.packageNameApproved
        $reviewHubNameApproved = $response.result.PSObject.Properties["reviewHub"] -and
            $null -ne $response.result.reviewHub -and
            $response.result.reviewHub.PSObject.Properties["isPackageNameApproved"] -and
            $response.result.reviewHub.isPackageNameApproved -is [bool] -and
            $response.result.reviewHub.isPackageNameApproved
        if ($version.IsPrerelease -and ($apiViewNameApproved -or $reviewHubNameApproved)) {
            Write-Host "Package $packageName $packageVersion has an approved package name. API approval is not required for prerelease versions."
            continue
        }

        $reasonDescription = if ([string]::IsNullOrWhiteSpace($reason)) { "" } else { " (reason: $reason)" }
        throw "Package $packageName $packageVersion is not approved for release$reasonDescription."
    }
    catch {
        Write-Error "Package approval failed for ${packageInfoFile}: $($_.Exception.Message)" -ErrorAction Continue
        $failures += "${packageInfoFile}: $($_.Exception.Message)"
    }
}

if ($failures.Count -gt 0) {
    throw "Package approval failed for $($failures.Count) package(s):`n$($failures -join "`n")"
}
