# Release History

## 3.0.0-beta.1 (2026-12-15)
### Breaking Changes

- Field `ProductSerialNumberStatus` of struct `PaloAltoNetworksCloudngfwOperationsClientListProductSerialNumberStatusResponse` has been removed

### Features Added

- Package API version: PaloAltoNetworks.Cloudngfw to `2026-11-27-preview`.
- New enum type `AiGatewayLogTargetType` with values `AiGatewayLogTargetTypeStorageAccount`
- New enum type `FirewallMode` with values `FirewallModeAIRSM`, `FirewallModeCNGFW`
- New enum type `LoadDistribution` with values `LoadDistributionDefault`, `LoadDistributionSourceIP`
- New enum type `TCPReset` with values `TCPResetDisabled`, `TCPResetEnabled`
- New function `NewAiGatewayLogSettingsResourcesClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*AiGatewayLogSettingsResourcesClient, error)`
- New function `*AiGatewayLogSettingsResourcesClient.CreateOrUpdate(ctx context.Context, resourceGroupName string, firewallName string, resource AiGatewayLogSettingsResource, options *AiGatewayLogSettingsResourcesClientCreateOrUpdateOptions) (AiGatewayLogSettingsResourcesClientCreateOrUpdateResponse, error)`
- New function `*AiGatewayLogSettingsResourcesClient.Delete(ctx context.Context, resourceGroupName string, firewallName string, options *AiGatewayLogSettingsResourcesClientDeleteOptions) (AiGatewayLogSettingsResourcesClientDeleteResponse, error)`
- New function `*AiGatewayLogSettingsResourcesClient.Get(ctx context.Context, resourceGroupName string, firewallName string, options *AiGatewayLogSettingsResourcesClientGetOptions) (AiGatewayLogSettingsResourcesClientGetResponse, error)`
- New function `*AiGatewayLogSettingsResourcesClient.NewListByFirewallPager(resourceGroupName string, firewallName string, options *AiGatewayLogSettingsResourcesClientListByFirewallOptions) *runtime.Pager[AiGatewayLogSettingsResourcesClientListByFirewallResponse]`
- New function `*ClientFactory.NewAiGatewayLogSettingsResourcesClient() *AiGatewayLogSettingsResourcesClient`
- New function `*ClientFactory.NewMarketplaceOffersClient() *MarketplaceOffersClient`
- New function `*ClientFactory.NewPaloAltoNetworksCloudngfwOperationsOperationGroupClient() *PaloAltoNetworksCloudngfwOperationsOperationGroupClient`
- New function `NewMarketplaceOffersClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*MarketplaceOffersClient, error)`
- New function `*MarketplaceOffersClient.Get(ctx context.Context, offerName string, options *MarketplaceOffersClientGetOptions) (MarketplaceOffersClientGetResponse, error)`
- New function `*MarketplaceOffersClient.NewListBySubscriptionPager(options *MarketplaceOffersClientListBySubscriptionOptions) *runtime.Pager[MarketplaceOffersClientListBySubscriptionResponse]`
- New function `NewPaloAltoNetworksCloudngfwOperationsOperationGroupClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*PaloAltoNetworksCloudngfwOperationsOperationGroupClient, error)`
- New function `*PaloAltoNetworksCloudngfwOperationsOperationGroupClient.ResolveStrataCloudManager(ctx context.Context, body ScmLinkCodeRequest, options *PaloAltoNetworksCloudngfwOperationsOperationGroupClientResolveStrataCloudManagerOptions) (PaloAltoNetworksCloudngfwOperationsOperationGroupClientResolveStrataCloudManagerResponse, error)`
- New struct `AiGatewayConfig`
- New struct `AiGatewayConfigUpdate`
- New struct `AiGatewayLogSettingsProperties`
- New struct `AiGatewayLogSettingsResource`
- New struct `AiGatewayLogSettingsResourceListResult`
- New struct `AiGatewayLogStorageAccount`
- New struct `MarketplaceOffersResult`
- New struct `MarketplacePlanInfo`
- New struct `OfferPlanGroup`
- New struct `OfferPlanGroupProperties`
- New struct `ScmLinkCodeRequest`
- New struct `StrataCloudManagerInstance`
- New field `AigwConfig`, `FirewallMode`, `SessionDrainTimeoutInMinutes` in struct `FirewallDeploymentProperties`
- New field `AigwConfig` in struct `FirewallResourceUpdateProperties`
- New field `IdleTimeoutInMinutes`, `LoadDistribution`, `TCPReset` in struct `FrontendSetting`
- New field `OutboundIdleTimeoutInMinutes`, `OutboundTCPReset` in struct `NetworkProfile`
- New field `ProductSerialNumberStatus` in struct `PaloAltoNetworksCloudngfwOperationsClientListProductSerialNumberStatusResponse`
- New field `ScmLinkCode` in struct `StrataCloudManagerConfig`


## 2.1.0-beta.1 (2026-12-15)
### Features Added

- New enum type `CustomCaptureConfigurationsProtocol` with values `CustomCaptureConfigurationsProtocolTCP`, `CustomCaptureConfigurationsProtocolUDP`
- New enum type `CustomCaptureConfigurationsStage` with values `CustomCaptureConfigurationsStageDrop`, `CustomCaptureConfigurationsStageFirewall`, `CustomCaptureConfigurationsStageReceive`, `CustomCaptureConfigurationsStageTransmit`
- New enum type `CustomCaptureConfigurationsStatus` with values `CustomCaptureConfigurationsStatusFailed`, `CustomCaptureConfigurationsStatusInProgress`, `CustomCaptureConfigurationsStatusSuccess`
- New function `*ClientFactory.NewCustomCaptureConfigurationsFirewallResourcesClient() *CustomCaptureConfigurationsFirewallResourcesClient`
- New function `*ClientFactory.NewLogIngestionSettingsResourcesClient() *LogIngestionSettingsResourcesClient`
- New function `NewCustomCaptureConfigurationsFirewallResourcesClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*CustomCaptureConfigurationsFirewallResourcesClient, error)`
- New function `*CustomCaptureConfigurationsFirewallResourcesClient.CreateOrUpdate(ctx context.Context, resourceGroupName string, firewallName string, resource CustomCaptureConfigurationsFirewallResource, options *CustomCaptureConfigurationsFirewallResourcesClientCreateOrUpdateOptions) (CustomCaptureConfigurationsFirewallResourcesClientCreateOrUpdateResponse, error)`
- New function `*CustomCaptureConfigurationsFirewallResourcesClient.Delete(ctx context.Context, resourceGroupName string, firewallName string, options *CustomCaptureConfigurationsFirewallResourcesClientDeleteOptions) (CustomCaptureConfigurationsFirewallResourcesClientDeleteResponse, error)`
- New function `*CustomCaptureConfigurationsFirewallResourcesClient.Get(ctx context.Context, resourceGroupName string, firewallName string, options *CustomCaptureConfigurationsFirewallResourcesClientGetOptions) (CustomCaptureConfigurationsFirewallResourcesClientGetResponse, error)`
- New function `*CustomCaptureConfigurationsFirewallResourcesClient.NewListByFirewallPager(resourceGroupName string, firewallName string, options *CustomCaptureConfigurationsFirewallResourcesClientListByFirewallOptions) *runtime.Pager[CustomCaptureConfigurationsFirewallResourcesClientListByFirewallResponse]`
- New function `NewLogIngestionSettingsResourcesClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*LogIngestionSettingsResourcesClient, error)`
- New function `*LogIngestionSettingsResourcesClient.CreateOrUpdate(ctx context.Context, resourceGroupName string, firewallName string, resource LogIngestionSettingsResource, options *LogIngestionSettingsResourcesClientCreateOrUpdateOptions) (LogIngestionSettingsResourcesClientCreateOrUpdateResponse, error)`
- New function `*LogIngestionSettingsResourcesClient.Delete(ctx context.Context, resourceGroupName string, firewallName string, options *LogIngestionSettingsResourcesClientDeleteOptions) (LogIngestionSettingsResourcesClientDeleteResponse, error)`
- New function `*LogIngestionSettingsResourcesClient.Get(ctx context.Context, resourceGroupName string, firewallName string, options *LogIngestionSettingsResourcesClientGetOptions) (LogIngestionSettingsResourcesClientGetResponse, error)`
- New function `*LogIngestionSettingsResourcesClient.NewListByFirewallPager(resourceGroupName string, firewallName string, options *LogIngestionSettingsResourcesClientListByFirewallOptions) *runtime.Pager[LogIngestionSettingsResourcesClientListByFirewallResponse]`
- New struct `CustomCaptureConfigurationsFilter`
- New struct `CustomCaptureConfigurationsFirewallResource`
- New struct `CustomCaptureConfigurationsFirewallResourceListResult`
- New struct `CustomCaptureConfigurationsProperties`
- New struct `LogDestinationV2`
- New struct `LogIngestionSettingsProperties`
- New struct `LogIngestionSettingsResource`
- New struct `LogIngestionSettingsResourceListResult`
- New struct `MonitorLogV2`
- New field `FirewallSKU` in struct `FirewallDeploymentProperties`


## 2.0.0 (2025-11-17)
### Breaking Changes

- Operation `*LocalRulestacksClient.ListAppIDs` has supported pagination, use `*LocalRulestacksClient.NewListAppIDsPager` instead.
- Operation `*LocalRulestacksClient.ListCountries` has supported pagination, use `*LocalRulestacksClient.NewListCountriesPager` instead.
- Operation `*LocalRulestacksClient.ListPredefinedURLCategories` has supported pagination, use `*LocalRulestacksClient.NewListPredefinedURLCategoriesPager` instead.

### Features Added

- New enum type `EnableStatus` with values `EnableStatusDisabled`, `EnableStatusEnabled`
- New enum type `ProductSerialStatusValues` with values `ProductSerialStatusValuesAllocated`, `ProductSerialStatusValuesInProgress`
- New enum type `RegistrationStatus` with values `RegistrationStatusNotRegistered`, `RegistrationStatusRegistered`
- New function `*ClientFactory.NewMetricsObjectFirewallClient() *MetricsObjectFirewallClient`
- New function `*ClientFactory.NewPaloAltoNetworksCloudngfwOperationsClient() *PaloAltoNetworksCloudngfwOperationsClient`
- New function `NewMetricsObjectFirewallClient(string, azcore.TokenCredential, *arm.ClientOptions) (*MetricsObjectFirewallClient, error)`
- New function `*MetricsObjectFirewallClient.BeginCreateOrUpdate(context.Context, string, string, MetricsObjectFirewallResource, *MetricsObjectFirewallClientBeginCreateOrUpdateOptions) (*runtime.Poller[MetricsObjectFirewallClientCreateOrUpdateResponse], error)`
- New function `*MetricsObjectFirewallClient.BeginDelete(context.Context, string, string, *MetricsObjectFirewallClientBeginDeleteOptions) (*runtime.Poller[MetricsObjectFirewallClientDeleteResponse], error)`
- New function `*MetricsObjectFirewallClient.Get(context.Context, string, string, *MetricsObjectFirewallClientGetOptions) (MetricsObjectFirewallClientGetResponse, error)`
- New function `*MetricsObjectFirewallClient.NewListByFirewallsPager(string, string, *MetricsObjectFirewallClientListByFirewallsOptions) *runtime.Pager[MetricsObjectFirewallClientListByFirewallsResponse]`
- New function `NewPaloAltoNetworksCloudngfwOperationsClient(string, azcore.TokenCredential, *arm.ClientOptions) (*PaloAltoNetworksCloudngfwOperationsClient, error)`
- New function `*PaloAltoNetworksCloudngfwOperationsClient.CreateProductSerialNumber(context.Context, *PaloAltoNetworksCloudngfwOperationsClientCreateProductSerialNumberOptions) (PaloAltoNetworksCloudngfwOperationsClientCreateProductSerialNumberResponse, error)`
- New function `*PaloAltoNetworksCloudngfwOperationsClient.ListCloudManagerTenants(context.Context, *PaloAltoNetworksCloudngfwOperationsClientListCloudManagerTenantsOptions) (PaloAltoNetworksCloudngfwOperationsClientListCloudManagerTenantsResponse, error)`
- New function `*PaloAltoNetworksCloudngfwOperationsClient.ListProductSerialNumberStatus(context.Context, *PaloAltoNetworksCloudngfwOperationsClientListProductSerialNumberStatusOptions) (PaloAltoNetworksCloudngfwOperationsClientListProductSerialNumberStatusResponse, error)`
- New function `*PaloAltoNetworksCloudngfwOperationsClient.ListSupportInfo(context.Context, *PaloAltoNetworksCloudngfwOperationsClientListSupportInfoOptions) (PaloAltoNetworksCloudngfwOperationsClientListSupportInfoResponse, error)`
- New struct `CloudManagerTenantList`
- New struct `MetricsObject`
- New struct `MetricsObjectFirewallResource`
- New struct `MetricsObjectFirewallResourceListResult`
- New struct `ProductSerialNumberRequestStatus`
- New struct `ProductSerialNumberStatus`
- New struct `StrataCloudManagerConfig`
- New struct `StrataCloudManagerInfo`
- New struct `SupportInfoModel`
- New field `IsStrataCloudManaged`, `StrataCloudManagerConfig` in struct `FirewallDeploymentProperties`
- New field `IsStrataCloudManaged`, `StrataCloudManagerConfig` in struct `FirewallResourceUpdateProperties`
- New field `IsStrataCloudManaged`, `StrataCloudManagerInfo` in struct `FirewallStatusProperty`
- New field `PrivateSourceNatRulesDestination` in struct `NetworkProfile`


## 1.1.0 (2023-11-24)
### Features Added

- Support for test fakes and OpenTelemetry trace spans.
- New field `TrustedRanges` in struct `NetworkProfile`


## 1.0.0 (2023-07-14)
### Other Changes

- Release stable version.

## 0.1.0 (2023-04-28)

The package of `github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/paloaltonetworksngfw/armpanngfw` is using our [next generation design principles](https://azure.github.io/azure-sdk/general_introduction.html).

To learn more, please refer to our documentation [Quick Start](https://aka.ms/azsdk/go/mgmt).
