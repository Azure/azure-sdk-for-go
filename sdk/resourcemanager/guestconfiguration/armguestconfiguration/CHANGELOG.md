# Release History

## 2.1.0-beta.1 (2026-12-06)
### Features Added

- New function `NewArcMachineInventoryApplicationsClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*ArcMachineInventoryApplicationsClient, error)`
- New function `*ArcMachineInventoryApplicationsClient.Get(ctx context.Context, resourceGroupName string, machineName string, applicationName string, options *ArcMachineInventoryApplicationsClientGetOptions) (ArcMachineInventoryApplicationsClientGetResponse, error)`
- New function `*ArcMachineInventoryApplicationsClient.NewListPager(resourceGroupName string, machineName string, options *ArcMachineInventoryApplicationsClientListOptions) *runtime.Pager[ArcMachineInventoryApplicationsClientListResponse]`
- New function `NewArcMachineInventoryCertificatesClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*ArcMachineInventoryCertificatesClient, error)`
- New function `*ArcMachineInventoryCertificatesClient.Get(ctx context.Context, resourceGroupName string, machineName string, certificateName string, options *ArcMachineInventoryCertificatesClientGetOptions) (ArcMachineInventoryCertificatesClientGetResponse, error)`
- New function `*ArcMachineInventoryCertificatesClient.NewListPager(resourceGroupName string, machineName string, options *ArcMachineInventoryCertificatesClientListOptions) *runtime.Pager[ArcMachineInventoryCertificatesClientListResponse]`
- New function `NewArcMachineInventoryDeviceInfosClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*ArcMachineInventoryDeviceInfosClient, error)`
- New function `*ArcMachineInventoryDeviceInfosClient.Get(ctx context.Context, resourceGroupName string, machineName string, deviceInfoName string, options *ArcMachineInventoryDeviceInfosClientGetOptions) (ArcMachineInventoryDeviceInfosClientGetResponse, error)`
- New function `*ArcMachineInventoryDeviceInfosClient.NewListPager(resourceGroupName string, machineName string, options *ArcMachineInventoryDeviceInfosClientListOptions) *runtime.Pager[ArcMachineInventoryDeviceInfosClientListResponse]`
- New function `NewArcMachineInventoryFirmwareResourcesClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*ArcMachineInventoryFirmwareResourcesClient, error)`
- New function `*ArcMachineInventoryFirmwareResourcesClient.Get(ctx context.Context, resourceGroupName string, machineName string, firmwareResourceName string, options *ArcMachineInventoryFirmwareResourcesClientGetOptions) (ArcMachineInventoryFirmwareResourcesClientGetResponse, error)`
- New function `*ArcMachineInventoryFirmwareResourcesClient.NewListPager(resourceGroupName string, machineName string, options *ArcMachineInventoryFirmwareResourcesClientListOptions) *runtime.Pager[ArcMachineInventoryFirmwareResourcesClientListResponse]`
- New function `NewArcMachineInventoryGroupsClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*ArcMachineInventoryGroupsClient, error)`
- New function `*ArcMachineInventoryGroupsClient.Get(ctx context.Context, resourceGroupName string, machineName string, groupName string, options *ArcMachineInventoryGroupsClientGetOptions) (ArcMachineInventoryGroupsClientGetResponse, error)`
- New function `*ArcMachineInventoryGroupsClient.NewListPager(resourceGroupName string, machineName string, options *ArcMachineInventoryGroupsClientListOptions) *runtime.Pager[ArcMachineInventoryGroupsClientListResponse]`
- New function `NewArcMachineInventoryServicesClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*ArcMachineInventoryServicesClient, error)`
- New function `*ArcMachineInventoryServicesClient.Get(ctx context.Context, resourceGroupName string, machineName string, serviceName string, options *ArcMachineInventoryServicesClientGetOptions) (ArcMachineInventoryServicesClientGetResponse, error)`
- New function `*ArcMachineInventoryServicesClient.NewListPager(resourceGroupName string, machineName string, options *ArcMachineInventoryServicesClientListOptions) *runtime.Pager[ArcMachineInventoryServicesClientListResponse]`
- New function `NewArcMachineInventoryUsersClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*ArcMachineInventoryUsersClient, error)`
- New function `*ArcMachineInventoryUsersClient.Get(ctx context.Context, resourceGroupName string, machineName string, userName string, options *ArcMachineInventoryUsersClientGetOptions) (ArcMachineInventoryUsersClientGetResponse, error)`
- New function `*ArcMachineInventoryUsersClient.NewListPager(resourceGroupName string, machineName string, options *ArcMachineInventoryUsersClientListOptions) *runtime.Pager[ArcMachineInventoryUsersClientListResponse]`
- New function `NewArcMachineInventoryWindowsRolesClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*ArcMachineInventoryWindowsRolesClient, error)`
- New function `*ArcMachineInventoryWindowsRolesClient.Get(ctx context.Context, resourceGroupName string, machineName string, windowsRoleName string, options *ArcMachineInventoryWindowsRolesClientGetOptions) (ArcMachineInventoryWindowsRolesClientGetResponse, error)`
- New function `*ArcMachineInventoryWindowsRolesClient.NewListPager(resourceGroupName string, machineName string, options *ArcMachineInventoryWindowsRolesClientListOptions) *runtime.Pager[ArcMachineInventoryWindowsRolesClientListResponse]`
- New function `*ClientFactory.NewArcMachineInventoryApplicationsClient() *ArcMachineInventoryApplicationsClient`
- New function `*ClientFactory.NewArcMachineInventoryCertificatesClient() *ArcMachineInventoryCertificatesClient`
- New function `*ClientFactory.NewArcMachineInventoryDeviceInfosClient() *ArcMachineInventoryDeviceInfosClient`
- New function `*ClientFactory.NewArcMachineInventoryFirmwareResourcesClient() *ArcMachineInventoryFirmwareResourcesClient`
- New function `*ClientFactory.NewArcMachineInventoryGroupsClient() *ArcMachineInventoryGroupsClient`
- New function `*ClientFactory.NewArcMachineInventoryServicesClient() *ArcMachineInventoryServicesClient`
- New function `*ClientFactory.NewArcMachineInventoryUsersClient() *ArcMachineInventoryUsersClient`
- New function `*ClientFactory.NewArcMachineInventoryWindowsRolesClient() *ArcMachineInventoryWindowsRolesClient`
- New function `*ClientFactory.NewVirtualMachineInventoryApplicationsClient() *VirtualMachineInventoryApplicationsClient`
- New function `*ClientFactory.NewVirtualMachineInventoryCertificatesClient() *VirtualMachineInventoryCertificatesClient`
- New function `*ClientFactory.NewVirtualMachineInventoryDeviceInfosClient() *VirtualMachineInventoryDeviceInfosClient`
- New function `*ClientFactory.NewVirtualMachineInventoryFirmwareResourcesClient() *VirtualMachineInventoryFirmwareResourcesClient`
- New function `*ClientFactory.NewVirtualMachineInventoryGroupsClient() *VirtualMachineInventoryGroupsClient`
- New function `*ClientFactory.NewVirtualMachineInventoryServicesClient() *VirtualMachineInventoryServicesClient`
- New function `*ClientFactory.NewVirtualMachineInventoryUsersClient() *VirtualMachineInventoryUsersClient`
- New function `*ClientFactory.NewVirtualMachineInventoryWindowsRolesClient() *VirtualMachineInventoryWindowsRolesClient`
- New function `NewVirtualMachineInventoryApplicationsClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*VirtualMachineInventoryApplicationsClient, error)`
- New function `*VirtualMachineInventoryApplicationsClient.Get(ctx context.Context, resourceGroupName string, vmName string, applicationName string, options *VirtualMachineInventoryApplicationsClientGetOptions) (VirtualMachineInventoryApplicationsClientGetResponse, error)`
- New function `*VirtualMachineInventoryApplicationsClient.NewListPager(resourceGroupName string, vmName string, options *VirtualMachineInventoryApplicationsClientListOptions) *runtime.Pager[VirtualMachineInventoryApplicationsClientListResponse]`
- New function `NewVirtualMachineInventoryCertificatesClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*VirtualMachineInventoryCertificatesClient, error)`
- New function `*VirtualMachineInventoryCertificatesClient.Get(ctx context.Context, resourceGroupName string, vmName string, certificateName string, options *VirtualMachineInventoryCertificatesClientGetOptions) (VirtualMachineInventoryCertificatesClientGetResponse, error)`
- New function `*VirtualMachineInventoryCertificatesClient.NewListPager(resourceGroupName string, vmName string, options *VirtualMachineInventoryCertificatesClientListOptions) *runtime.Pager[VirtualMachineInventoryCertificatesClientListResponse]`
- New function `NewVirtualMachineInventoryDeviceInfosClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*VirtualMachineInventoryDeviceInfosClient, error)`
- New function `*VirtualMachineInventoryDeviceInfosClient.Get(ctx context.Context, resourceGroupName string, vmName string, deviceInfoName string, options *VirtualMachineInventoryDeviceInfosClientGetOptions) (VirtualMachineInventoryDeviceInfosClientGetResponse, error)`
- New function `*VirtualMachineInventoryDeviceInfosClient.NewListPager(resourceGroupName string, vmName string, options *VirtualMachineInventoryDeviceInfosClientListOptions) *runtime.Pager[VirtualMachineInventoryDeviceInfosClientListResponse]`
- New function `NewVirtualMachineInventoryFirmwareResourcesClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*VirtualMachineInventoryFirmwareResourcesClient, error)`
- New function `*VirtualMachineInventoryFirmwareResourcesClient.Get(ctx context.Context, resourceGroupName string, vmName string, firmwareResourceName string, options *VirtualMachineInventoryFirmwareResourcesClientGetOptions) (VirtualMachineInventoryFirmwareResourcesClientGetResponse, error)`
- New function `*VirtualMachineInventoryFirmwareResourcesClient.NewListPager(resourceGroupName string, vmName string, options *VirtualMachineInventoryFirmwareResourcesClientListOptions) *runtime.Pager[VirtualMachineInventoryFirmwareResourcesClientListResponse]`
- New function `NewVirtualMachineInventoryGroupsClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*VirtualMachineInventoryGroupsClient, error)`
- New function `*VirtualMachineInventoryGroupsClient.Get(ctx context.Context, resourceGroupName string, vmName string, groupName string, options *VirtualMachineInventoryGroupsClientGetOptions) (VirtualMachineInventoryGroupsClientGetResponse, error)`
- New function `*VirtualMachineInventoryGroupsClient.NewListPager(resourceGroupName string, vmName string, options *VirtualMachineInventoryGroupsClientListOptions) *runtime.Pager[VirtualMachineInventoryGroupsClientListResponse]`
- New function `NewVirtualMachineInventoryServicesClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*VirtualMachineInventoryServicesClient, error)`
- New function `*VirtualMachineInventoryServicesClient.Get(ctx context.Context, resourceGroupName string, vmName string, serviceName string, options *VirtualMachineInventoryServicesClientGetOptions) (VirtualMachineInventoryServicesClientGetResponse, error)`
- New function `*VirtualMachineInventoryServicesClient.NewListPager(resourceGroupName string, vmName string, options *VirtualMachineInventoryServicesClientListOptions) *runtime.Pager[VirtualMachineInventoryServicesClientListResponse]`
- New function `NewVirtualMachineInventoryUsersClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*VirtualMachineInventoryUsersClient, error)`
- New function `*VirtualMachineInventoryUsersClient.Get(ctx context.Context, resourceGroupName string, vmName string, userName string, options *VirtualMachineInventoryUsersClientGetOptions) (VirtualMachineInventoryUsersClientGetResponse, error)`
- New function `*VirtualMachineInventoryUsersClient.NewListPager(resourceGroupName string, vmName string, options *VirtualMachineInventoryUsersClientListOptions) *runtime.Pager[VirtualMachineInventoryUsersClientListResponse]`
- New function `NewVirtualMachineInventoryWindowsRolesClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*VirtualMachineInventoryWindowsRolesClient, error)`
- New function `*VirtualMachineInventoryWindowsRolesClient.Get(ctx context.Context, resourceGroupName string, vmName string, windowsRoleName string, options *VirtualMachineInventoryWindowsRolesClientGetOptions) (VirtualMachineInventoryWindowsRolesClientGetResponse, error)`
- New function `*VirtualMachineInventoryWindowsRolesClient.NewListPager(resourceGroupName string, vmName string, options *VirtualMachineInventoryWindowsRolesClientListOptions) *runtime.Pager[VirtualMachineInventoryWindowsRolesClientListResponse]`
- New struct `InventoryApplication`
- New struct `InventoryApplicationList`
- New struct `InventoryApplicationProperties`
- New struct `InventoryCertificate`
- New struct `InventoryCertificateList`
- New struct `InventoryCertificateProperties`
- New struct `InventoryDeviceInfo`
- New struct `InventoryDeviceInfoList`
- New struct `InventoryDeviceInfoProperties`
- New struct `InventoryFirmwareResource`
- New struct `InventoryFirmwareResourceList`
- New struct `InventoryFirmwareResourceProperties`
- New struct `InventoryGroup`
- New struct `InventoryGroupList`
- New struct `InventoryGroupProperties`
- New struct `InventoryService`
- New struct `InventoryServiceList`
- New struct `InventoryServiceProperties`
- New struct `InventoryUser`
- New struct `InventoryUserList`
- New struct `InventoryUserProperties`
- New struct `InventoryWindowsRole`
- New struct `InventoryWindowsRoleList`
- New struct `InventoryWindowsRoleProperties`


## 2.0.0 (2026-06-24)
### Breaking Changes

- Struct `ErrorResponse` has been removed
- Struct `ErrorResponseError` has been removed
- Struct `ProxyResource` has been removed
- Struct `Resource` has been removed

### Features Added

- New function `*AssignmentsVMSSClient.CreateOrUpdate(ctx context.Context, resourceGroupName string, vmssName string, name string, parameters Assignment, options *AssignmentsVMSSClientCreateOrUpdateOptions) (AssignmentsVMSSClientCreateOrUpdateResponse, error)`
- New function `*ClientFactory.NewConnectedVMwarevSphereAssignmentsClient() *ConnectedVMwarevSphereAssignmentsClient`
- New function `*ClientFactory.NewConnectedVMwarevSphereAssignmentsReportsClient() *ConnectedVMwarevSphereAssignmentsReportsClient`
- New function `NewConnectedVMwarevSphereAssignmentsClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*ConnectedVMwarevSphereAssignmentsClient, error)`
- New function `*ConnectedVMwarevSphereAssignmentsClient.CreateOrUpdate(ctx context.Context, resourceGroupName string, vmName string, guestConfigurationAssignmentName string, parameters Assignment, options *ConnectedVMwarevSphereAssignmentsClientCreateOrUpdateOptions) (ConnectedVMwarevSphereAssignmentsClientCreateOrUpdateResponse, error)`
- New function `*ConnectedVMwarevSphereAssignmentsClient.Delete(ctx context.Context, resourceGroupName string, vmName string, guestConfigurationAssignmentName string, options *ConnectedVMwarevSphereAssignmentsClientDeleteOptions) (ConnectedVMwarevSphereAssignmentsClientDeleteResponse, error)`
- New function `*ConnectedVMwarevSphereAssignmentsClient.Get(ctx context.Context, resourceGroupName string, vmName string, guestConfigurationAssignmentName string, options *ConnectedVMwarevSphereAssignmentsClientGetOptions) (ConnectedVMwarevSphereAssignmentsClientGetResponse, error)`
- New function `*ConnectedVMwarevSphereAssignmentsClient.NewListPager(resourceGroupName string, vmName string, options *ConnectedVMwarevSphereAssignmentsClientListOptions) *runtime.Pager[ConnectedVMwarevSphereAssignmentsClientListResponse]`
- New function `NewConnectedVMwarevSphereAssignmentsReportsClient(subscriptionID string, credential azcore.TokenCredential, options *arm.ClientOptions) (*ConnectedVMwarevSphereAssignmentsReportsClient, error)`
- New function `*ConnectedVMwarevSphereAssignmentsReportsClient.Get(ctx context.Context, resourceGroupName string, vmName string, guestConfigurationAssignmentName string, reportID string, options *ConnectedVMwarevSphereAssignmentsReportsClientGetOptions) (ConnectedVMwarevSphereAssignmentsReportsClientGetResponse, error)`
- New function `*ConnectedVMwarevSphereAssignmentsReportsClient.List(ctx context.Context, resourceGroupName string, vmName string, guestConfigurationAssignmentName string, options *ConnectedVMwarevSphereAssignmentsReportsClientListOptions) (ConnectedVMwarevSphereAssignmentsReportsClientListResponse, error)`
- New field `NextLink` in struct `AssignmentList`
- New field `NextLink` in struct `AssignmentReportList`
- New field `ContentManagedIdentity` in struct `Navigation`
- New field `NextLink` in struct `OperationList`


## 1.2.0 (2023-11-24)
### Features Added

- Support for test fakes and OpenTelemetry trace spans.


## 1.1.1 (2023-04-14)
### Bug Fixes

- Fix serialization bug of empty value of `any` type.


## 1.1.0 (2023-03-28)
### Features Added

- New struct `ClientFactory` which is a client factory used to create any client in this module


## 1.0.0 (2022-05-17)

The package of `github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/guestconfiguration/armguestconfiguration` is using our [next generation design principles](https://azure.github.io/azure-sdk/general_introduction.html) since version 1.0.0, which contains breaking changes.

To migrate the existing applications to the latest version, please refer to [Migration Guide](https://aka.ms/azsdk/go/mgmt/migration).

To learn more, please refer to our documentation [Quick Start](https://aka.ms/azsdk/go/mgmt).