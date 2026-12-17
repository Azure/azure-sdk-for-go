# Release History

## 1.0.0 (2026-12-17)
### Breaking Changes

- Enum `SKUMixPlacementAllocationStrategy` has been removed
- Enum `SKUMixPlacementCapacityLimitReason` has been removed
- Enum `SKUMixPlacementCapacityType` has been removed
- Enum `SKUMixPlacementOSType` has been removed
- Enum `SKUMixPlacementPartialFulfillmentReason` has been removed
- Enum `SKUMixPlacementPriority` has been removed
- Enum `SKUMixPlacementZonalDistributionStrategy` has been removed
- Function `*ClientFactory.NewSKUMixPlacementScoresClient` has been removed
- Function `NewSKUMixPlacementScoresClient` has been removed
- Function `*SKUMixPlacementScoresClient.Get` has been removed
- Function `*SKUMixPlacementScoresClient.Post` has been removed
- Struct `SKUMixPlacementBase` has been removed
- Struct `SKUMixPlacementCapacityLimit` has been removed
- Struct `SKUMixPlacementCapacityProfile` has been removed
- Struct `SKUMixPlacementDeploymentChoice` has been removed
- Struct `SKUMixPlacementInstanceDescription` has been removed
- Struct `SKUMixPlacementItem` has been removed
- Struct `SKUMixPlacementProperties` has been removed
- Struct `SKUMixPlacementRequest` has been removed
- Struct `SKUMixPlacementResponse` has been removed
- Struct `SKUMixPlacementSpotPriorityProfile` has been removed
- Struct `SKUMixPlacementVMSize` has been removed
- Struct `SKUMixPlacementZoneAllocationPolicy` has been removed
- Struct `SKUMixPlacementZonePreference` has been removed

### Features Added

- Package API version: Microsoft.Compute to `2026-12-05`.
- New enum type `SpotPlacementPriority` with values `SpotPlacementPrioritySpot`, `SpotPlacementPrioritySpotPlus`
- New field `Priority` in struct `SpotPlacementScoresInput`
- New field `Priority` in struct `SpotPlacementScoresResponse`


## 0.4.0 (2026-11-05)
### Breaking Changes

- Type of `PlacementScore.Score` has been changed from `*string` to `*PlacementScoreValue`
- Struct `ComputeDiagnosticBase` has been removed
- Struct `DiagnosticProperties` has been removed
- Field `IsQuotaAvailable` of struct `PlacementScore` has been removed
- Field `ComputeDiagnosticBase` of struct `SpotPlacementScoresClientGetResponse` has been removed

### Features Added

- New enum type `PlacementScoreValue` with values `PlacementScoreValueDataNotFoundOrStale`, `PlacementScoreValueHigh`, `PlacementScoreValueInsufficientQuota`, `PlacementScoreValueLow`, `PlacementScoreValueMedium`, `PlacementScoreValueRestrictedSKUNotAvailable`
- New function `*ClientFactory.NewComputePlacementScoresClient() *ComputePlacementScoresClient`
- New function `NewComputePlacementScoresClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*ComputePlacementScoresClient, error)`
- New function `*ComputePlacementScoresClient.Get(ctx context.Context, location string, options *ComputePlacementScoresClientGetOptions) (ComputePlacementScoresClientGetResponse, error)`
- New function `*ComputePlacementScoresClient.Post(ctx context.Context, location string, computePlacementScoresInput ComputePlacementScoresInput, options *ComputePlacementScoresClientPostOptions) (ComputePlacementScoresClientPostResponse, error)`
- New struct `ComputePlacementScoresBase`
- New struct `ComputePlacementScoresInput`
- New struct `ComputePlacementScoresResponse`
- New struct `PlacementScoresProperties`
- New struct `SpotPlacementScoresBase`
- New field `PlacementPreference` in struct `PlacementScore`
- New anonymous field `SpotPlacementScoresBase` in struct `SpotPlacementScoresClientGetResponse`


## 0.3.0 (2026-08-28)
### Breaking Changes

- Field `ID` of struct `SKUMixPlacementDeploymentChoice` has been removed
- Field `CapacityMax` of struct `SKUMixPlacementItem` has been removed

### Features Added

- New enum type `SKUMixPlacementCapacityLimitReason` with values `SKUMixPlacementCapacityLimitReasonInsufficientCapacity`, `SKUMixPlacementCapacityLimitReasonInsufficientQuota`, `SKUMixPlacementCapacityLimitReasonNone`, `SKUMixPlacementCapacityLimitReasonSKUNotAvailable`
- New struct `SKUMixPlacementCapacityLimit`
- New field `CapacityLimits`, `ID` in struct `SKUMixPlacementResponse`


## 0.2.0 (2026-08-03)
### Features Added

- New enum type `SKUMixPlacementAllocationStrategy` with values `SKUMixPlacementAllocationStrategyEvictionOptimized`, `SKUMixPlacementAllocationStrategyLowestPrice`, `SKUMixPlacementAllocationStrategyPrioritized`
- New enum type `SKUMixPlacementCapacityType` with values `SKUMixPlacementCapacityTypeVCPU`, `SKUMixPlacementCapacityTypeVM`
- New enum type `SKUMixPlacementOSType` with values `SKUMixPlacementOSTypeLinux`, `SKUMixPlacementOSTypeWindows`
- New enum type `SKUMixPlacementPartialFulfillmentReason` with values `SKUMixPlacementPartialFulfillmentReasonInsufficientCapacity`, `SKUMixPlacementPartialFulfillmentReasonInsufficientQuota`, `SKUMixPlacementPartialFulfillmentReasonNone`
- New enum type `SKUMixPlacementPriority` with values `SKUMixPlacementPriorityRegular`, `SKUMixPlacementPrioritySpot`
- New enum type `SKUMixPlacementZonalDistributionStrategy` with values `SKUMixPlacementZonalDistributionStrategyBestEffortBalanced`, `SKUMixPlacementZonalDistributionStrategyBestEffortSingleZone`, `SKUMixPlacementZonalDistributionStrategyPrioritized`
- New function `*ClientFactory.NewSKUMixPlacementScoresClient() *SKUMixPlacementScoresClient`
- New function `NewSKUMixPlacementScoresClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*SKUMixPlacementScoresClient, error)`
- New function `*SKUMixPlacementScoresClient.Get(ctx context.Context, location string, options *SKUMixPlacementScoresClientGetOptions) (SKUMixPlacementScoresClientGetResponse, error)`
- New function `*SKUMixPlacementScoresClient.Post(ctx context.Context, location string, skuMixPlacementRequest SKUMixPlacementRequest, options *SKUMixPlacementScoresClientPostOptions) (SKUMixPlacementScoresClientPostResponse, error)`
- New struct `SKUMixPlacementBase`
- New struct `SKUMixPlacementCapacityProfile`
- New struct `SKUMixPlacementDeploymentChoice`
- New struct `SKUMixPlacementInstanceDescription`
- New struct `SKUMixPlacementItem`
- New struct `SKUMixPlacementProperties`
- New struct `SKUMixPlacementRequest`
- New struct `SKUMixPlacementResponse`
- New struct `SKUMixPlacementSpotPriorityProfile`
- New struct `SKUMixPlacementVMSize`
- New struct `SKUMixPlacementZoneAllocationPolicy`
- New struct `SKUMixPlacementZonePreference`


## 0.1.0 (2025-09-22)
### Other Changes

The package of `github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armrecommender` is using our [next generation design principles](https://azure.github.io/azure-sdk/general_introduction.html).

To learn more, please refer to our documentation [Quick Start](https://aka.ms/azsdk/go/mgmt).