# Copyright (c) Microsoft Corporation. All rights reserved.
# Licensed under the MIT License.

function Test-GoApiReviewRequired($PackageInfo) {
    if (-not $PackageInfo.PSObject.Properties["SdkType"] -or
        [string]::IsNullOrWhiteSpace([string] $PackageInfo.SdkType) -or
        -not $PackageInfo.PSObject.Properties["IsNewSdk"] -or
        $PackageInfo.IsNewSdk -isnot [bool]) {
        throw "Package info must contain SdkType and a Boolean IsNewSdk."
    }

    return $PackageInfo.SdkType -eq "client" -and $PackageInfo.IsNewSdk
}
