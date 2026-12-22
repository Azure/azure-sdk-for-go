# Release History

## 2.0.0 (2026-12-10)
### Breaking Changes

- Function `NewClient` parameter(s) have been changed from `(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions)` to `(credential azcore.TokenCredential, options *arm.ClientOptions)`
- Type of `AccountProperties.ProvisioningState` has been changed from `*string` to `*ResourceProvisioningState`
- Type of `AccountUpdateParameters.Properties` has been changed from `*AccountProperties` to `*AccountUpdateProperties`
- Type of `AccountUpdateParameters.SKU` has been changed from `*SKU` to `*SKUUpdate`
- Type of `CustomerManagedKeyEncryption.KeyEncryptionKeyIdentity` has been changed from `*CustomerManagedKeyEncryptionKeyIdentity` to `*KeyEncryptionKeyIdentity`
- `KindGen1` from enum `Kind` has been removed
- `NameS0`, `NameS1` from enum `Name` has been removed
- Enum `IdentityType` has been removed
- Function `*Client.NewListSubscriptionOperationsPager` has been removed
- Function `*ClientFactory.NewCreatorsClient` has been removed
- Function `NewCreatorsClient` has been removed
- Function `*CreatorsClient.CreateOrUpdate` has been removed
- Function `*CreatorsClient.Delete` has been removed
- Function `*CreatorsClient.Get` has been removed
- Function `*CreatorsClient.NewListByAccountPager` has been removed
- Function `*CreatorsClient.Update` has been removed
- Operation `*AccountsClient.CreateOrUpdate` has been changed to LRO, use `*AccountsClient.BeginCreateOrUpdate` instead.
- Operation `*AccountsClient.Delete` has been changed to LRO, use `*AccountsClient.BeginDelete` instead.
- Operation `*AccountsClient.Update` has been changed to LRO, use `*AccountsClient.BeginUpdate` instead.
- Struct `Creator` has been removed
- Struct `CreatorList` has been removed
- Struct `CreatorProperties` has been removed
- Struct `CreatorUpdateParameters` has been removed
- Struct `CustomerManagedKeyEncryptionKeyIdentity` has been removed
- Struct `Dimension` has been removed
- Struct `ErrorResponse` has been removed
- Struct `MetricSpecification` has been removed
- Struct `OperationDetail` has been removed
- Struct `OperationProperties` has been removed
- Struct `Operations` has been removed
- Struct `Resource` has been removed
- Struct `ServiceSpecification` has been removed
- Struct `TrackedResource` has been removed
- Field `Operations` of struct `ClientListOperationsResponse` has been removed

### Features Added

- Package API version: Microsoft.Maps to `2026-12-01`.
- New enum type `ActionType` with values `ActionTypeInternal`
- New enum type `KeyEncryptionKeyIdentityType` with values `KeyEncryptionKeyIdentityTypeDelegatedResourceIdentity`, `KeyEncryptionKeyIdentityTypeSystemAssignedIdentity`, `KeyEncryptionKeyIdentityTypeUserAssignedIdentity`
- New enum type `Origin` with values `OriginSystem`, `OriginUser`, `OriginUserSystem`
- New enum type `PrivateEndpointConnectionProvisioningState` with values `PrivateEndpointConnectionProvisioningStateCreating`, `PrivateEndpointConnectionProvisioningStateDeleting`, `PrivateEndpointConnectionProvisioningStateFailed`, `PrivateEndpointConnectionProvisioningStateSucceeded`
- New enum type `PrivateEndpointServiceConnectionStatus` with values `PrivateEndpointServiceConnectionStatusApproved`, `PrivateEndpointServiceConnectionStatusPending`, `PrivateEndpointServiceConnectionStatusRejected`
- New enum type `PublicNetworkAccess` with values `PublicNetworkAccessDisabled`, `PublicNetworkAccessEnabled`
- New enum type `ResourceProvisioningState` with values `ResourceProvisioningStateCanceled`, `ResourceProvisioningStateFailed`, `ResourceProvisioningStateSucceeded`
- New function `*ClientFactory.NewOperationStatusClient() *OperationStatusClient`
- New function `*ClientFactory.NewPrivateEndpointConnectionsClient() *PrivateEndpointConnectionsClient`
- New function `*ClientFactory.NewPrivateLinkResourcesClient() *PrivateLinkResourcesClient`
- New function `NewOperationStatusClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*OperationStatusClient, error)`
- New function `*OperationStatusClient.Get(ctx context.Context, location string, operationID string, options *OperationStatusClientGetOptions) (OperationStatusClientGetResponse, error)`
- New function `NewPrivateEndpointConnectionsClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*PrivateEndpointConnectionsClient, error)`
- New function `*PrivateEndpointConnectionsClient.BeginCreate(ctx context.Context, resourceGroupName string, accountName string, privateEndpointConnectionName string, properties PrivateEndpointConnection, options *PrivateEndpointConnectionsClientBeginCreateOptions) (*runtime.Poller[PrivateEndpointConnectionsClientCreateResponse], error)`
- New function `*PrivateEndpointConnectionsClient.BeginDelete(ctx context.Context, resourceGroupName string, accountName string, privateEndpointConnectionName string, options *PrivateEndpointConnectionsClientBeginDeleteOptions) (*runtime.Poller[PrivateEndpointConnectionsClientDeleteResponse], error)`
- New function `*PrivateEndpointConnectionsClient.Get(ctx context.Context, resourceGroupName string, accountName string, privateEndpointConnectionName string, options *PrivateEndpointConnectionsClientGetOptions) (PrivateEndpointConnectionsClientGetResponse, error)`
- New function `*PrivateEndpointConnectionsClient.NewListByAccountPager(resourceGroupName string, accountName string, options *PrivateEndpointConnectionsClientListByAccountOptions) *runtime.Pager[PrivateEndpointConnectionsClientListByAccountResponse]`
- New function `NewPrivateLinkResourcesClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*PrivateLinkResourcesClient, error)`
- New function `*PrivateLinkResourcesClient.Get(ctx context.Context, resourceGroupName string, accountName string, privateLinkResourceName string, options *PrivateLinkResourcesClientGetOptions) (PrivateLinkResourcesClientGetResponse, error)`
- New function `*PrivateLinkResourcesClient.NewListByAccountPager(resourceGroupName string, accountName string, options *PrivateLinkResourcesClientListByAccountOptions) *runtime.Pager[PrivateLinkResourcesClientListByAccountResponse]`
- New struct `AccountUpdateProperties`
- New struct `KeyEncryptionKeyIdentity`
- New struct `LocationsItem`
- New struct `Operation`
- New struct `OperationListResult`
- New struct `OperationStatusResult`
- New struct `PrivateEndpoint`
- New struct `PrivateEndpointConnection`
- New struct `PrivateEndpointConnectionList`
- New struct `PrivateEndpointConnectionProperties`
- New struct `PrivateLinkResource`
- New struct `PrivateLinkResourceList`
- New struct `PrivateLinkResourceProperties`
- New struct `PrivateLinkServiceConnectionState`
- New struct `SKUUpdate`
- New field `Locations`, `PrivateEndpointConnections`, `PublicNetworkAccess` in struct `AccountProperties`
- New anonymous field `OperationListResult` in struct `ClientListOperationsResponse`


## 1.1.0 (2023-11-24)
### Features Added

- Support for test fakes and OpenTelemetry trace spans.


## 1.0.0 (2023-08-25)
### Breaking Changes

- Type of `ManagedServiceIdentity.Type` has been changed from `*ResourceIdentityType` to `*ManagedServiceIdentityType`
- Type of `ManagedServiceIdentity.UserAssignedIdentities` has been changed from `map[string]*Components1Jq1T4ISchemasManagedserviceidentityPropertiesUserassignedidentitiesAdditionalproperties` to `map[string]*UserAssignedIdentity`
- Enum `ResourceIdentityType` has been removed
- Struct `Components1Jq1T4ISchemasManagedserviceidentityPropertiesUserassignedidentitiesAdditionalproperties` has been removed

### Features Added

- New value `SigningKeyManagedIdentity` added to enum type `SigningKey`
- New enum type `IdentityType` with values `IdentityTypeDelegatedResourceIdentity`, `IdentityTypeSystemAssignedIdentity`, `IdentityTypeUserAssignedIdentity`
- New enum type `InfrastructureEncryption` with values `InfrastructureEncryptionDisabled`, `InfrastructureEncryptionEnabled`
- New enum type `ManagedServiceIdentityType` with values `ManagedServiceIdentityTypeNone`, `ManagedServiceIdentityTypeSystemAssigned`, `ManagedServiceIdentityTypeSystemAssignedUserAssigned`, `ManagedServiceIdentityTypeUserAssigned`
- New struct `CustomerManagedKeyEncryption`
- New struct `CustomerManagedKeyEncryptionKeyIdentity`
- New struct `Encryption`
- New struct `UserAssignedIdentity`
- New field `Encryption` in struct `AccountProperties`
- New field `LockAggregationType`, `SourceMdmNamespace`, `SupportedAggregationTypes` in struct `MetricSpecification`


## 0.6.1 (2023-04-14)
### Bug Fixes

- Fix serialization bug of empty value of `any` type.


## 0.6.0 (2023-03-31)
### Features Added

- New struct `ClientFactory` which is a client factory used to create any client in this module


## 0.5.0 (2022-05-18)

The package of `github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/maps/armmaps` is using our [next generation design principles](https://azure.github.io/azure-sdk/general_introduction.html) since version 0.5.0, which contains breaking changes.

To migrate the existing applications to the latest version, please refer to [Migration Guide](https://aka.ms/azsdk/go/mgmt/migration).

To learn more, please refer to our documentation [Quick Start](https://aka.ms/azsdk/go/mgmt).