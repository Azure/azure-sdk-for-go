BeforeAll {
  $repoRoot = (Resolve-Path (Join-Path $PSScriptRoot .. .. ..)).Path
  $approvalScript = Join-Path $repoRoot 'eng/scripts/Get-GoPackageApprovalStatus.ps1'
  $markReleasedScript = Join-Path $repoRoot 'eng/scripts/Mark-GoPackageReleased.ps1'
  $confirmPublishedScript = Join-Path $repoRoot 'eng/scripts/Confirm-GoPackagePublished.ps1'

  function global:azsdk {
    param([Parameter(ValueFromRemainingArguments = $true)] [object[]] $Arguments)
    if ($Arguments.Count -eq 1 -and $Arguments[0] -eq '--version') {
      $global:AzSdkVersionRequests++
      $global:LASTEXITCODE = 0
      return $global:AzSdkVersion
    }
    $global:AzSdkArguments = @($Arguments)
    if ($null -ne $global:AzSdkExitCode) {
      $global:LASTEXITCODE = $global:AzSdkExitCode
    }
    else {
      $result = $global:AzSdkResponse | ConvertFrom-Json
      $global:LASTEXITCODE = if ($result.result.isApproved) { 0 } else { 1 }
    }
    return $global:AzSdkResponse
  }
}

AfterAll {
  Remove-Item Function:\azsdk -ErrorAction SilentlyContinue
  Remove-Variable AzSdkArguments, AzSdkResponse, AzSdkExitCode, AzSdkVersion, AzSdkVersionRequests, LanguageShort, ApiViewTestRequired, ApiViewTestError -Scope Global -ErrorAction SilentlyContinue
}

Describe 'Go release approval' {
  BeforeEach {
    $testRoot = Join-Path $TestDrive ([guid]::NewGuid().ToString())
    $packageInfoDirectory = Join-Path $testRoot 'PackageInfo/sdk/service'
    New-Item -ItemType Directory -Path $packageInfoDirectory -Force | Out-Null
    $packageInfoFile = Join-Path $packageInfoDirectory 'example.json'
    @{
      Name = 'sdk/service/example'
      ArtifactName = 'sdk/service/example'
      Version = '1.2.3'
      SdkType = 'client'
      IsNewSdk = $true
      ReleaseStatus = '2026-01-01'
    } | ConvertTo-Json | Set-Content -Path $packageInfoFile
    $global:LanguageShort = 'go'
    $global:AzSdkArguments = @()
    $global:AzSdkExitCode = $null
    $global:AzSdkVersion = '0.6.55'
    $global:AzSdkVersionRequests = 0
  }

  It 'rejects CLI versions without Hub package-name approval support' {
    $global:AzSdkVersion = '0.6.54'
    { & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' } |
      Should -Throw '*version 0.6.55 or later is required*'
    $global:AzSdkArguments | Should -BeNullOrEmpty
  }

  It 'accepts APIView approval without an API hash' {
    $global:AzSdkResponse = '{"operation_status":"Succeeded","result":{"isApproved":true,"finalSource":"APIView","reason":"approved"}}'
    & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk'
    ($global:AzSdkArguments -join '|') | Should -Match "\-\-language\|go\|\-\-package-name\|sdk/service/example\|\-\-package-version\|1\.2\.3"
    $global:AzSdkArguments | Should -Not -Contain '--api-hash'
  }

  It 'passes the generated API hash to the release approval command' {
    $packageInfo = Get-Content $packageInfoFile -Raw | ConvertFrom-Json
    $packageInfo | Add-Member -NotePropertyName ApiHash -NotePropertyValue ('a' * 64)
    $packageInfo | ConvertTo-Json | Set-Content -Path $packageInfoFile
    $global:AzSdkResponse = '{"operation_status":"Succeeded","result":{"isApproved":true,"finalSource":"reviewHub","reason":"approved"}}'

    & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' -RequireApiHash

    ($global:AzSdkArguments -join '|') | Should -Match "--api-hash\|$('a' * 64)"
  }

  It 'uses the same full package name as release recording' {
    $packageInfo = Get-Content $packageInfoFile -Raw | ConvertFrom-Json
    $packageInfo | Add-Member -NotePropertyName Group -NotePropertyValue 'example-group'
    $packageInfo | ConvertTo-Json | Set-Content -Path $packageInfoFile
    $global:AzSdkResponse = '{"operation_status":"Succeeded","result":{"isApproved":true}}'

    & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk'

    ($global:AzSdkArguments -join '|') | Should -Match '--package-name\|example-group:sdk/service/example\|'
  }

  It 'blocks release when a required API hash is missing' {
    { & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' -RequireApiHash } |
      Should -Throw '*valid API hash*'
  }

  It 'blocks release when the required API hash is malformed' {
    $packageInfo = Get-Content $packageInfoFile -Raw | ConvertFrom-Json
    $packageInfo | Add-Member -NotePropertyName ApiHash -NotePropertyValue ('A' * 64)
    $packageInfo | ConvertTo-Json | Set-Content -Path $packageInfoFile
    { & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' -RequireApiHash } |
      Should -Throw '*valid API hash*'
  }

  It 'blocks release when <Reason> is returned' -TestCases @(
    @{ Reason = 'missingApiHash' }
    @{ Reason = 'packageNameNotApproved' }
  ) {
    param($Reason)
    $global:AzSdkResponse = @{
      operation_status = 'Succeeded'
      result = @{ isApproved = $false; finalSource = 'reviewHub'; reason = $Reason }
    } | ConvertTo-Json -Compress
    { & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' } |
      Should -Throw "*not approved for release*reason: $Reason*"
    $global:AzSdkArguments | Should -Not -Contain '--api-hash'
  }

  It 'reports a denial when no reason is returned' {
    $global:AzSdkResponse = '{"operation_status":"Succeeded","result":{"isApproved":false}}'
    { & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' } |
      Should -Throw '*not approved for release.*'
  }

  It 'allows a prerelease with an approved package name while API approval is pending' {
    $packageInfo = Get-Content $packageInfoFile -Raw | ConvertFrom-Json
    $packageInfo.Version = '1.2.3-beta.1'
    $packageInfo | ConvertTo-Json | Set-Content -Path $packageInfoFile
    $global:AzSdkResponse = @{
      operation_status = 'Succeeded'
      result = @{
        isApproved = $false
        finalSource = 'reviewHub'
        reason = 'packageNameApproved'
        apiView = @{ isApproved = $false; packageNameApproved = $true; reason = 'packageNameApproved' }
      }
    } | ConvertTo-Json -Compress

    & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk'

    $global:AzSdkArguments | Should -Not -Contain '--api-hash'
  }

  It 'allows a prerelease when only API Review Hub approves the package name' {
    $packageInfo = Get-Content $packageInfoFile -Raw | ConvertFrom-Json
    $packageInfo.Version = '1.2.3-beta.1'
    $packageInfo | ConvertTo-Json | Set-Content -Path $packageInfoFile
    $global:AzSdkResponse = @{
      operation_status = 'Succeeded'
      result = @{
        isApproved = $false
        finalSource = 'reviewHub'
        reason = 'packageNameApproved'
        reviewHub = @{ isPackageNameApproved = $true }
        apiView = @{ isApproved = $false; packageNameApproved = $false; reason = 'packageNamePending' }
      }
    } | ConvertTo-Json -Compress

    & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk'

    $global:AzSdkArguments | Should -Not -Contain '--api-hash'
  }

  It 'blocks a prerelease when neither backend approves the package name' {
    $packageInfo = Get-Content $packageInfoFile -Raw | ConvertFrom-Json
    $packageInfo.Version = '1.2.3-beta.1'
    $packageInfo | ConvertTo-Json | Set-Content -Path $packageInfoFile
    $global:AzSdkResponse = @{
      operation_status = 'Succeeded'
      result = @{
        isApproved = $false
        finalSource = 'reviewHub'
        reason = 'packageNamePending'
        reviewHub = @{ isPackageNameApproved = $false }
        apiView = @{ isApproved = $false; packageNameApproved = $false; reason = 'packageNamePending' }
      }
    } | ConvertTo-Json -Compress

    { & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' } |
      Should -Throw '*not approved for release*'
  }

  It 'does not allow a stable version with only package-name approval' {
    $global:AzSdkResponse = @{
      operation_status = 'Succeeded'
      result = @{
        isApproved = $false
        finalSource = 'reviewHub'
        reason = 'packageNameApproved'
        apiView = @{ isApproved = $false; packageNameApproved = $true; reason = 'packageNameApproved' }
      }
    } | ConvertTo-Json -Compress

    { & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' } |
      Should -Throw '*not approved for release*'
  }

  It 'skips the CLI and hash for an exempt <SdkType> package' -TestCases @(
    @{ SdkType = 'eng'; Name = 'eng/tools/generator'; IsNewSdk = $true }
    @{ SdkType = 'mgmt'; Name = 'sdk/resourcemanager/example/armexample'; IsNewSdk = $true }
    @{ SdkType = 'client'; Name = 'sdk/service/example'; IsNewSdk = $false }
  ) {
    param($SdkType, $Name, $IsNewSdk)
    $packageInfo = Get-Content $packageInfoFile -Raw | ConvertFrom-Json
    $packageInfo.Name = $Name
    $packageInfo.SdkType = $SdkType
    $packageInfo.IsNewSdk = $IsNewSdk
    $packageInfo | ConvertTo-Json | Set-Content -Path $packageInfoFile
    $missingExecutable = Join-Path $testRoot 'missing-azsdk'
    & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath $missingExecutable -RequireApiHash
    $global:AzSdkVersionRequests | Should -Be 0
  }

  It 'still checks a required package when the preceding package is exempt' {
    $exemptFile = Join-Path $testRoot 'management.json'
    @{
      Name = 'sdk/resourcemanager/example/armexample'; Version = '1.2.3'
      SdkType = 'mgmt'; IsNewSdk = $true; ReleaseStatus = '2026-01-01'
    } | ConvertTo-Json | Set-Content $exemptFile
    $global:AzSdkResponse = '{"operation_status":"Succeeded","result":{"isApproved":false,"reason":"packageNameNotApproved"}}'

    { & $approvalScript -PackageInfoFiles @($exemptFile, $packageInfoFile) -AzSdkExePath 'azsdk' } |
      Should -Throw '*reason: packageNameNotApproved*'
    $global:AzSdkVersionRequests | Should -Be 1
    ($global:AzSdkArguments -join '|') | Should -Match '\-\-package-name\|sdk/service/example'
  }

  It 'allows a Hub-only approved prerelease using the real denial envelope' {
    $packageInfo = Get-Content $packageInfoFile -Raw | ConvertFrom-Json
    $packageInfo.Version = '1.2.3-beta.1'
    $packageInfo | Add-Member -NotePropertyName ApiHash -NotePropertyValue ('a' * 64)
    $packageInfo | ConvertTo-Json | Set-Content -Path $packageInfoFile
    $global:AzSdkExitCode = 1
    $global:AzSdkResponse = @{
      operation_status = 'Failed'
      response_error = 'Release gate is not approved.'
      result = @{
        isApproved = $false
        reason = 'apiNotApproved'
        reviewHub = @{ statusCode = 200; isPackageNameApproved = $true }
        apiView = @{ statusCode = 201; packageNameApproved = $false }
      }
    } | ConvertTo-Json -Depth 10 -Compress

    & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' -RequireApiHash
    $global:AzSdkArguments | Should -Contain '--api-hash'
  }

  It 'allows an APIView-only approved prerelease using the real denial envelope' {
    $packageInfo = Get-Content $packageInfoFile -Raw | ConvertFrom-Json
    $packageInfo.Version = '1.2.3-beta.1'
    $packageInfo | Add-Member -NotePropertyName ApiHash -NotePropertyValue ('a' * 64)
    $packageInfo | ConvertTo-Json | Set-Content -Path $packageInfoFile
    $global:AzSdkExitCode = 1
    $global:AzSdkResponse = @{
      operation_status = 'Failed'
      response_error = 'Release gate is not approved.'
      result = @{
        isApproved = $false
        reason = 'packageNameApproved'
        reviewHub = @{ statusCode = 503; isPackageNameApproved = $false }
        apiView = @{ statusCode = 201; packageNameApproved = $true }
      }
    } | ConvertTo-Json -Depth 10 -Compress

    & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' -RequireApiHash
  }

  It 'rejects incomplete package review classification' {
    $packageInfo = Get-Content $packageInfoFile -Raw | ConvertFrom-Json
    $packageInfo.PSObject.Properties.Remove('IsNewSdk')
    $packageInfo | ConvertTo-Json | Set-Content -Path $packageInfoFile
    { & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' -RequireApiHash } |
      Should -Throw '*Boolean IsNewSdk*'
  }

  It 'surfaces operational CLI errors instead of treating them as approval denials' {
    $global:AzSdkResponse = @{
      operation_status = 'Failed'
      response_error = 'approval service unavailable'
      result = @{ isApproved = $false; finalSource = 'none'; reason = 'queryFailed' }
    } | ConvertTo-Json -Compress

    { & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' } |
      Should -Throw '*approval service unavailable*'
  }

  It 'surfaces CLI errors when a result is absent' {
    $global:AzSdkExitCode = 1
    $global:AzSdkResponse = '{"operation_status":"Failed","response_error":"credential unavailable"}'
    { & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' } |
      Should -Throw '*credential unavailable*'
  }

  It 'includes captured CLI output and exit code when JSON is malformed' {
    $global:AzSdkExitCode = 7
    $global:AzSdkResponse = 'unexpected CLI failure'
    { & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' } |
      Should -Throw '*exit code 7*unexpected CLI failure*'
  }

  It 'does not treat failed backend queries as a completed denial for a required package' {
    $global:AzSdkExitCode = 1
    $global:AzSdkResponse = @{
      operation_status = 'Failed'
      response_error = 'Both services unavailable'
      result = @{
        isApproved = $false
        reason = 'queryFailed'
        reviewHub = @{ statusCode = 503; isPackageNameApproved = $false }
        apiView = @{ statusCode = 503; packageNameApproved = $false }
      }
    } | ConvertTo-Json -Depth 10 -Compress
    { & $approvalScript -PackageInfoFiles @($packageInfoFile) -AzSdkExePath 'azsdk' } |
      Should -Throw '*Both services unavailable*'
  }
}

Describe 'APIView revision submission' {
  It 'defers approval in Analyze without suppressing revision submission' {
    $scripts = Join-Path $TestDrive 'eng/scripts'
    $commonScripts = Join-Path $TestDrive 'eng/common/scripts'
    New-Item -ItemType Directory -Force -Path $scripts, $commonScripts | Out-Null
    Copy-Item (Join-Path $repoRoot 'eng/scripts/apiview-helpers.ps1') $scripts
    @'
$IsApiviewStatusCheckRequiredFn = 'Get-go-ApiviewStatusCheckRequirement'
function Get-AllPackageInfoFromRepo($ServiceDirectory) {
  [PSCustomObject]@{ Name = 'sdk/service/example' }
}
'@ | Set-Content (Join-Path $commonScripts 'common.ps1')
    @'
param($ArtifactList, $ArtifactPath, $SourceBranch, $DefaultBranch, $ConfigFileDir, $RepoName, $BuildId, $MarkPackageAsShipped)
. (Join-Path $PSScriptRoot common.ps1)
$global:ApiViewTestRequired = if (Test-Path "Function:$IsApiviewStatusCheckRequiredFn") {
  & $IsApiviewStatusCheckRequiredFn $ArtifactList[0]
} else { $true }
if ($global:ApiViewTestError) { Write-Error 'APIView upload failed' }
'@ | Set-Content (Join-Path $commonScripts 'Create-APIReview.ps1')
    . (Join-Path $scripts 'apiview-helpers.ps1')
    $global:ApiViewTestError = $false
    $arguments = @{
      ServiceDirectory = 'service/example'; ArtifactPath = 'artifact'; SourceBranch = 'main'
      DefaultBranch = 'main'; ConfigFileDir = 'info'
    }
    New-APIViewFromCI @arguments
    $global:ApiViewTestRequired | Should -BeTrue
    New-APIViewFromCI @arguments -DeferApprovalToRelease $true
    $global:ApiViewTestRequired | Should -BeFalse
    $global:ApiViewTestError = $true
    { New-APIViewFromCI @arguments -DeferApprovalToRelease $true } | Should -Throw '*APIView upload failed*'
    $analyze = Get-Content (Join-Path $repoRoot 'eng/pipelines/templates/steps/analyze.yml') -Raw
    $analyze | Should -Match '-DeferApprovalToRelease \$true'
  }
}

Describe 'Go release recording' {
  BeforeEach {
    $packageInfoFile = Join-Path $TestDrive 'release.json'
    @{
      Name = 'sdk/service/example'
      Group = 'example-group'
      Version = '1.2.3'
      ApiHash = 'a' * 64
    } | ConvertTo-Json | Set-Content $packageInfoFile
    $global:LanguageShort = 'go'
    $global:AzSdkArguments = @()
    $global:AzSdkExitCode = 0
    $global:AzSdkVersion = '0.6.55'
    $global:AzSdkVersionRequests = 0
    $global:AzSdkResponse = @{
      operation_status = 'Succeeded'
      api_review_hub = @{ isReleased = $true; releasedApiHash = 'a' * 64 }
      api_view = @{ isReleased = $true }
    } | ConvertTo-Json -Compress
  }

  It 'marks the matching package, version and hash released' {
    { & $markReleasedScript -PackageInfoFile $packageInfoFile -AzSdkExePath 'azsdk' } | Should -Not -Throw
    ($global:AzSdkArguments -join '|') | Should -Be (@(
      'package', 'mark-released', '--language', 'go',
      '--package-name', 'example-group:sdk/service/example',
      '--package-version', '1.2.3', '--api-hash', ('a' * 64), '--output', 'json'
    ) -join '|')
  }

  It 'fails when Hub has not confirmed the released hash despite APIView success' -TestCases @(
    @{ Hub = $null }
    @{ Hub = @{ skipped = $true } }
    @{ Hub = @{ isReleased = 'true'; releasedApiHash = 'a' * 64 } }
    @{ Hub = @{ isReleased = $false; releasedApiHash = 'a' * 64 } }
    @{ Hub = @{ isReleased = $true; releasedApiHash = 'b' * 64 } }
  ) {
    param($Hub)
    $global:AzSdkResponse = @{
      operation_status = 'Succeeded'
      api_review_hub = $Hub
      api_view = @{ isReleased = $true }
    } | ConvertTo-Json -Compress
    { & $markReleasedScript -PackageInfoFile $packageInfoFile -AzSdkExePath 'azsdk' } |
      Should -Throw '*API Review Hub did not confirm release*'
  }

  It 'requires a hash before calling the CLI' {
    $packageInfo = Get-Content $packageInfoFile -Raw | ConvertFrom-Json
    $packageInfo.PSObject.Properties.Remove('ApiHash')
    $packageInfo | ConvertTo-Json | Set-Content $packageInfoFile
    { & $markReleasedScript -PackageInfoFile $packageInfoFile -AzSdkExePath 'azsdk' } |
      Should -Throw '*non-empty ApiHash*'
    $global:AzSdkVersionRequests | Should -Be 0
  }

  It 'surfaces CLI errors and malformed responses' {
    $global:AzSdkExitCode = 1
    $global:AzSdkResponse = '{"operation_status":"Failed","response_errors":["Hub unavailable"]}'
    { & $markReleasedScript -PackageInfoFile $packageInfoFile -AzSdkExePath 'azsdk' } |
      Should -Throw '*Hub unavailable*'
    $global:AzSdkResponse = 'unexpected CLI failure'
    { & $markReleasedScript -PackageInfoFile $packageInfoFile -AzSdkExePath 'azsdk' } |
      Should -Throw '*unexpected CLI failure*'
  }
}

Describe 'Go release pipeline' {
  It 'checks approval before creating a release tag' {
    $template = Get-Content (Join-Path $repoRoot 'eng/pipelines/templates/jobs/archetype-go-release.yml') -Raw
    $tagJob = $template.IndexOf('- job: TagRepository')
    $tagJob | Should -BeGreaterThan -1
    $prepareHash = $template.IndexOf('displayName: Prepare Go API review hash', $tagJob)
    $approval = $template.IndexOf('displayName: Check Package Approval Status', $tagJob)
    $otherTriggers = $template.IndexOf('displayName: Check Package Approval Status for other release triggers', $tagJob)
    $tag = $template.IndexOf('/steps/create-tags-and-git-release.yml', $tagJob)

    $prepareHash | Should -BeGreaterThan $tagJob
    $approval | Should -BeGreaterThan $prepareHash
    $otherTriggers | Should -BeGreaterThan $prepareHash
    $tag | Should -BeGreaterThan $approval
    $tag | Should -BeGreaterThan $otherTriggers
    ([regex]::Matches($template.Substring($prepareHash, $tag - $prepareHash), '-RequireApiHash')).Count | Should -Be 2
    $install = $template.IndexOf('/steps/install-azsdk-cli.yml', $prepareHash)
    foreach ($section in @(
      $template.Substring($install, $approval - $install)
      $template.Substring($approval, $otherTriggers - $approval)
      $template.Substring($otherTriggers, $tag - $otherTriggers)
    )) {
      $section | Should -Match "eq\(variables\['GoApiReviewRequired'\], 'true'\)"
    }
  }

  It 'records a confirmed publication after preparing any missing hash and CLI' {
    $template = Get-Content (Join-Path $repoRoot 'eng/pipelines/templates/jobs/archetype-go-release.yml') -Raw
    $tag = $template.IndexOf('/steps/create-tags-and-git-release.yml')
    $confirm = $template.IndexOf('displayName: Verify the Go package was published', $tag)
    $prepare = $template.IndexOf('displayName: Prepare Go API hash for release recording', $confirm)
    $install = $template.IndexOf('/steps/install-azsdk-cli.yml', $prepare)
    $mark = $template.IndexOf('displayName: Mark Go package released', $install)
    $confirm | Should -BeGreaterThan $tag
    $prepare | Should -BeGreaterThan $confirm
    $install | Should -BeGreaterThan $prepare
    $mark | Should -BeGreaterThan $install

    $recording = $template.Substring($tag, $mark - $tag)
    $recording | Should -Match 'IncludeReviewExempt'
    $recording | Should -Match "ne\(variables\['GoReviewHashPrepared'\], 'true'\)"
    $recording | Should -Match "eq\(variables\['Skip.MarkPackageReleased'\], 'true'\)"
    $recording | Should -Match "eq\(variables\['IsRequesterAuthorizedToSkipApiReview'\], 'true'\)"
    $markSection = $template.Substring($mark, $template.IndexOf('- download: current', $mark) - $mark)
    $markSection | Should -Match 'Mark-GoPackageReleased.ps1'
    $markSection | Should -Match "eq\(variables\['Skip.MarkPackageReleased'\], 'true'\)"
    $markSection | Should -Match "eq\(variables\['IsRequesterAuthorizedToSkipApiReview'\], 'true'\)"
    $recording | Should -Match "eq\(variables\['System.TeamProject'\], 'internal'\)"
  }
}

Describe 'Confirming Go package publication' {
  BeforeAll {
    function global:git {
      param([Parameter(ValueFromRemainingArguments = $true)] [object[]] $Arguments)
      $global:LASTEXITCODE = $global:GitExitCode
      return $global:GitRemoteRefs
    }
  }
  AfterAll {
    Remove-Item Function:\git
    Remove-Variable GitExitCode, GitRemoteRefs -Scope Global
  }
  BeforeEach {
    $packageInfoPath = Join-Path $TestDrive 'published-package.json'
    @{ Name = 'sdk/service/example'; Version = '1.2.3' } |
      ConvertTo-Json | Set-Content -Path $packageInfoPath
    $expectedCommit = 'a' * 40
    $tag = 'refs/tags/sdk/service/example/v1.2.3'
    $global:GitExitCode = 0
    $global:GitRemoteRefs = @()
  }

  It 'accepts a lightweight or annotated tag for the source commit' {
    $global:GitRemoteRefs = @("$expectedCommit`t$tag")
    { & $confirmPublishedScript -PackageInfoFile $packageInfoPath -ExpectedCommit $expectedCommit } | Should -Not -Throw
    $global:GitRemoteRefs = @("$('b' * 40)`t$tag", "$expectedCommit`t${tag}^{}")
    { & $confirmPublishedScript -PackageInfoFile $packageInfoPath -ExpectedCommit $expectedCommit } | Should -Not -Throw
  }

  It 'rejects a missing tag or a tag for a different commit' {
    $global:GitExitCode = 2
    { & $confirmPublishedScript -PackageInfoFile $packageInfoPath -ExpectedCommit $expectedCommit } | Should -Throw '*was not found*'
    $global:GitExitCode = 0
    $global:GitRemoteRefs = @("$('b' * 40)`t$tag")
    { & $confirmPublishedScript -PackageInfoFile $packageInfoPath -ExpectedCommit $expectedCommit } | Should -Throw '*does not point to the source commit*'
  }

  It 'reports failures querying the remote repository' {
    $global:GitExitCode = 128
    { & $confirmPublishedScript -PackageInfoFile $packageInfoPath -ExpectedCommit $expectedCommit } | Should -Throw '*Failed to query published tag*'
  }
}
