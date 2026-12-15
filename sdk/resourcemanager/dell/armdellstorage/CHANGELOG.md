# Release History

## 1.1.0-beta.1 (2026-12-15)
### Features Added

- Package API version: Dell.Storage to `2026-03-01-preview`.
- New function `*FileSystemsClient.LatestLinkedSaaS(ctx context.Context, resourceGroupName string, filesystemName string, options *FileSystemsClientLatestLinkedSaaSOptions) (FileSystemsClientLatestLinkedSaaSResponse, error)`
- New struct `LatestLinkedSaaSResponse`
- New field `SaasResourceID` in struct `MarketplaceDetails`


## 1.0.0 (2025-12-30)
### Other Changes

The package of `github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/dell/armdellstorage` is using our [next generation design principles](https://azure.github.io/azure-sdk/general_introduction.html) since version 1.0.0, which contains breaking changes.

To migrate the existing applications to the latest version, please refer to [Migration Guide](https://aka.ms/azsdk/go/mgmt/migration).

To learn more, please refer to our documentation [Quick Start](https://aka.ms/azsdk/go/mgmt).


## 0.1.0 (2025-05-07)
### Other Changes

The package of `github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/dell/armdellstorage` is using our [next generation design principles](https://azure.github.io/azure-sdk/general_introduction.html).

To learn more, please refer to our documentation [Quick Start](https://aka.ms/azsdk/go/mgmt).
