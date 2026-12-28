# Migrate from armsaas to armmarketplacesaas

The `github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/saas/armsaas` module is deprecated. Use `github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/marketplace/armmarketplacesaas` for new development. The replacement is currently a beta release.

## Install and update imports

```sh
go get github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/marketplace/armmarketplacesaas
```

Replace the `armsaas` import with:

```go
import "github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/marketplace/armmarketplacesaas"
```

After migrating your application and tests, remove the old dependency with `go mod tidy`.

## Update clients and operations

The old module uses service API version `2018-03-01-beta`; the replacement uses `2026-04-01`. They are not drop-in replacements: review request and response models, options, enums, and service behavior for each operation.

For example, to get a subscription-level resource, change:

```go
factory, err := armsaas.NewClientFactory(subscriptionID, credential, nil)
if err != nil {
    return err
}
response, err := factory.NewSubscriptionLevelClient().Get(ctx, resourceGroupName, resourceName, nil)
```

to:

```go
factory, err := armmarketplacesaas.NewClientFactory(subscriptionID, credential, nil)
if err != nil {
    return err
}
response, err := factory.NewSaasSubscriptionLevelClient().Get(ctx, resourceGroupName, resourceName, nil)
```

Handle the returned error and adapt uses of `response` to the new response and resource types. Both examples assume `ctx`, `subscriptionID`, `credential`, `resourceGroupName`, and `resourceName` are already defined.

| Old API | Replacement to evaluate |
| --- | --- |
| `SubscriptionLevelClient` resource operations | `SaasSubscriptionLevelClient`; create uses `SaasResource`, update uses `SaasResourceUpdate`, and `BeginUpdateToUnsubscribed` becomes `BeginUnsubscribe` with `UnsubscribeOptions`. |
| `SubscriptionLevelClient.NewListByAzureSubscriptionPager` | `SaasSubscriptionLevelGlobalClient.NewListByAzureSubscriptionPager` |
| `Client.GetResource`, `BeginUpdateResource`, and `BeginDelete` | `SaasTenantLevelClient.GetResource`, `BeginUpdateResource`, and `BeginDeleteResource`; update and delete parameters differ. |
| `ResourcesClient.NewListPager` and `ListAccessToken` | `SaasTenantLevelClient.NewListPager` and `ListAccessToken` |
| `OperationsClient.NewListPager` | `OperationsClient.NewListPager` |

The replacement does not expose direct counterparts for `Client.BeginCreateResource`, `ApplicationsClient.NewListPager`, or `SubscriptionLevelClient.BeginMoveResources`. The old `OperationClient.BeginGet` polls an operation-results endpoint; the new `SaasOperationStatusesClient` exposes separate tenant and subscription operation-status endpoints, so review their behavior rather than treating them as a direct rename. Check that the replacement supports all required scenarios before migrating.

See the [replacement module README](https://github.com/Azure/azure-sdk-for-go/blob/main/sdk/resourcemanager/marketplace/armmarketplacesaas/README.md) and its client examples for more details.

## Deprecation and support

The final `armsaas` patch release is planned as `v0.7.1`. No end-of-support or removal date has been announced. The package remains available during the deprecation period; see the [Azure SDK support policy](https://aka.ms/azsdk/support-policies).
