# Azure Go SDK Breaking Changes Review and Resolution Guide

The Azure Go SDK generally prohibits breaking changes unless they result from service behavior modifications or [acceptable Go emitter updates](#breaking-changes-that-can-be-accepted). This guide helps you identify, review, and resolve breaking changes that may occur in new SDK versions due to service's TypeSpec specification update or emitter regeneration. For migration of service specifications from Swagger to TypeSpec, refer to this [doc](https://github.com/Azure/azure-sdk-for-go/blob/main/documentation/development/breaking-changes/sdk-breaking-changes-guide-migration.md).

## Resolve With Client Customizations

Some breaking changes can be resolved through client customizations. You should follow the guidelines below to review and resolve breaking changes.

Client customizations should be implemented in a file named `client.tsp` located in the service's specification directory alongside the main entry point `main.tsp`. This `client.tsp` becomes the new specification entry point, so import `main.tsp` in the `client.tsp` file. **Do not** import `client.tsp` in the `main.tsp` file. **Do not** modify the entry point in `tspconfig.yaml`.

```tsp
import "./main.tsp";
import "@azure-tools/typespec-client-generator-core";

using Azure.ClientGenerator.Core;
using MainNamespaceInMainTsp; // Replace with the actual main namespace in main.tsp

// Add your customizations here
```

## Go-Specific Naming Mechanisms

Before reviewing individual breaking changes, keep in mind that **the generated Go name sometimes differs from the TypeSpec name**. The Go emitter applies several transforms while generating code, so a TypeSpec name does not always map 1:1 to the Go symbol shown in the changelog. When authoring client customizations you must target the **TypeSpec name**, even though the changelog reports the **Go name**.

### Stuttering Cut (Package-Prefix Trimming)

To avoid stuttering (e.g. `webpubsub.WebPubSubSettings`), the emitter trims the package name prefix from type, client, and enum names when the name starts with the package name on a word boundary. For example, in the `webpubsub` package, `WebPubSubSettings` is generated as `Settings`. This means a TypeSpec model named `WebPubSubSettings` appears as `Settings` in Go, and any rename you make in `client.tsp` must reference the **TypeSpec name** (`WebPubSubSettings`), not the trimmed Go name (`Settings`). Constant/enum stuttering can additionally be toggled with the `fix-const-stuttering` emitter option.

### List and LRO Operation Naming

Go applies fixed naming rules to operations based on their kind:

- **Paged operations** (TypeSpec `@list`) are prefixed with `New` and suffixed with `Pager`: an op `list` becomes `NewListPager`, `listByResourceGroup` becomes `NewListByResourceGroupPager`.
- **Long-running operations** (LRO) are prefixed with `Begin`: an op `create` becomes `BeginCreate`.

When resolving an operation rename, account for these affixes: the Go changelog may show `NewListXxxPager` or `BeginXxx`, but a `@@clientName` customization targets the underlying TypeSpec operation name (`xxx`).

## 1. Model/Enum/Union Name Changes

**Changelog Pattern**:

```md
- Struct `A` has been removed
- New struct `B`
```

**Spec Pattern**:

```tsp
@renamedFrom(Versions.v2, "A")
model B {
  prop: string
}
```

**Breaking**: An exported type `A` is renamed to `B`, invalidating any references to `A`.

**Reason**: The type was renamed in the TypeSpec specification using `@renamedFrom`, so the generated Go type name changes accordingly. Note that the Go name may differ from the TypeSpec name due to the [Stuttering Cut](#stuttering-cut-package-prefix-trimming); always target the TypeSpec name in your customization.

**Resolution**:

Use client customization to restore the original type name:

```tsp
@@clientName(B, "A", "go");
```

## 2. Property Name Changes

**Changelog Pattern**:

```md
- Field `A` of struct `Test` has been removed
- New field `B` in struct `Test`
```

**Spec Pattern**:

```tsp
model Test {
  @renamedFrom(Versions.v2, "a")
  b: string
}
```

**Breaking**: The exported field `A` on struct `Test` is renamed to `B`, breaking field access patterns.

**Reason**: The property was renamed in the TypeSpec specification using `@renamedFrom`, so the generated Go field name changes accordingly. The owning model name may be affected by the [Stuttering Cut](#stuttering-cut-package-prefix-trimming); reference the TypeSpec model and property names in your customization.

**Resolution**:

Use client customization to restore the original property name:

```tsp
@@clientName(Test.b, "a", "go");
```

## 3. Operation Name Changes

**Changelog Pattern**:

```md
- Function `*xxx.A` has been removed
- New function `*xxx.B(xxx) *xxx`
```

**Spec Pattern**:

```tsp
@renamedFrom(Versions.v2, "a")
op b(): void;
```

**Breaking**: The client method `A` is renamed to `B`, breaking any callers of the original method.

**Reason**: The operation was renamed in the TypeSpec specification using `@renamedFrom`, so the generated client method name changes accordingly. The Go method may carry the `New...Pager` or `Begin` affixes described in [List and LRO Operation Naming](#list-and-lro-operation-naming); the `@@clientName` target is the bare TypeSpec operation name.

**Resolution**:

Use client customization to restore the original operation name:

```tsp
@@clientName(b, "a", "go");
```

## 4. Enum Value Name Changes

**Changelog Pattern**:

```md
- `A` from enum `Test` has been removed
- New value `B` added to enum type `Test`
```

**Spec Pattern**:

```tsp
enum Test {
  @renamedFrom(Versions.v1, "a")
  b: "b",
}
```

**Breaking**: The exported enum value `A` is renamed to `B`, breaking references to the original constant.

**Reason**: The enum value was renamed in the TypeSpec specification using `@renamedFrom`, so the generated Go constant name changes accordingly. The enum type name may be affected by the [Stuttering Cut](#stuttering-cut-package-prefix-trimming); reference the TypeSpec enum and value names in your customization.

**Resolution**:

Use client customization to restore the original enum value name:

```tsp
@@clientName(Test.b, "a", "go");
```

## 5. Long-Running Operation (LRO) Changes

**Changelog Pattern**:

```md
- Operation `*xxx.A` has been changed to LRO, use `*xxx.BeginA` instead.
- Operation `*xxx.BeginB` has been changed to non-LRO, use `*xxx.B` instead.
```

**Breaking**: An operation switches between synchronous and long-running form, which changes both the method name (`A` ↔ `BeginA`) and the return type (direct result ↔ poller). The `Begin` prefix is applied automatically per [List and LRO Operation Naming](#list-and-lro-operation-naming).

**Reason**: The service's TypeSpec operation template (e.g., switching to/from an `*Async` ARM template) was changed to mark the operation as long-running or non-long-running.

**Resolution**: Cannot be resolved through client customizations.

## 6. Paging Operation Changes

**Changelog Pattern**:

```md
- Function `*xxx.NewListAPager` has been removed
- New function `*xxx.A(xxx) (xxx, error)`
```

**Breaking**: An operation switches between paged and non-paged form, which changes both the method name (`NewListAPager` ↔ `A`) and the return type (pager ↔ direct result). The `New` prefix and `Pager` suffix are applied automatically per [List and LRO Operation Naming](#list-and-lro-operation-naming).

**Reason**: The service's TypeSpec operation template was changed to mark the operation as paged or non-paged (e.g., adding or removing `@list` / a paged template).

**Resolution**: Cannot be resolved through client customizations.

## 7. Property Type Changes

**Changelog Pattern**:

```md
- Type of `Test.Prop` has been changed from `*string` to `*int32`
```

**Spec Pattern**:

```tsp
model Test {
  @typeChangedFrom(Versions.v2, "string")
  prop: int32
}
```

**Breaking**: The type of an exported field `Test.Prop` changes from `*string` to `*int32`, requiring callers to update their code with type conversions or different value handling.

**Reason**: The property's type was modified in the TypeSpec specification using `@typeChangedFrom`.

**Resolution**: Cannot be resolved through client customizations.

## 8. Parameter Type Changes

**Changelog Pattern**:

```md
- Function `*xxx.Test` parameter(s) have been changed from `(string)` to `(int32)`
```

**Spec Pattern**:

```tsp
op test(
  @typeChangedFrom(Versions.v2, "string")
  prop: int32
): void;
```

**Breaking**: The type of a parameter on `*xxx.Test` changes from `string` to `int32`, breaking the method signature for callers.

**Reason**: The operation parameter's type was modified in the TypeSpec specification using `@typeChangedFrom`.

**Resolution**: Cannot be resolved through client customizations.

## 9. Response Type Changes

**Changelog Pattern**:

```md
- Type of `xxxTestResponse.Result` has been changed from `*string` to `*int32`
```

**Spec Pattern**:

```tsp
op test(): {
  @returnTypeChangedFrom(Versions.v2, "string")
  @body result: int32
};
```

**Breaking**: The type of a response field changes from `*string` to `*int32`, breaking callers that read the response.

**Reason**: The operation's return type was modified in the TypeSpec specification using `@returnTypeChangedFrom`.

**Resolution**: Cannot be resolved through client customizations.

## 10. Property Deletion

**Changelog Pattern**:

```md
- Field `DeletedProp` of struct `Test` has been removed
```

**Spec Pattern**:

```tsp
model Test {
  @removed(Versions.v2)
  deletedProp: string;

  remainingProp: string;
}
```

**Breaking**: The exported field `DeletedProp` on struct `Test` is no longer available, causing compilation errors for any code that reads or writes it.

**Reason**: The property was removed in the TypeSpec specification using `@removed`.

**Resolution**: Cannot be resolved through client customizations.

## 11. Parameter Deletion

**Changelog Pattern**:

```md
- Function `*xxx.Test` parameter(s) have been changed from `(string)` to `()`
```

**Spec Pattern**:

```tsp
op test(
  @removed(Versions.v2)
  deletedParam: string
): void;
```

**Breaking**: A parameter is removed from `*xxx.Test`, breaking the method signature for callers.

**Reason**: The operation parameter was removed in the TypeSpec specification using `@removed`.

**Resolution**: Cannot be resolved through client customizations.

## 12. Operation Deletion

**Changelog Pattern**:

```md
- Function `*xxx.Test` has been removed
```

**Spec Pattern**:

```tsp
@removed(Versions.v2)
op test(): void;
```

**Breaking**: The client method `*xxx.Test` is no longer available, breaking any caller that invoked it.

**Reason**: The operation was removed in the TypeSpec specification using `@removed`.

**Resolution**: Cannot be resolved through client customizations.

## 13. Model Deletion

**Changelog Pattern**:

```md
- Struct `Test` has been removed
```

**Spec Pattern**:

```tsp
@removed(Versions.v2)
model Test {
  prop: string
}
```

**Breaking**: The exported type `Test` is no longer available, breaking any code that references the type.

**Reason**: The model was removed in the TypeSpec specification using `@removed`.

**Resolution**: Cannot be resolved through client customizations.

## 14. Required Parameter Addition

**Changelog Pattern**:

```md
- Function `*xxx.Test` parameter(s) have been changed from `(string)` to `(string, int32)`
```

**Spec Pattern**:

```tsp
op test(
  existingParam: string,
  @added(Versions.v2)
  newParam: string
): void;
```

**Breaking**: A new required parameter is added to `*xxx.Test`, breaking existing call sites which must now supply the additional argument.

**Reason**: A new required parameter was added to the operation in the TypeSpec specification using `@added`.

**Resolution**: Cannot be resolved through client customizations.

## 15. Optional to Required Parameter Changes

**Changelog Pattern**:

```md
- Function `*xxx.Test` parameter(s) have been changed from `()` to `(string)`
- Field `Param` of struct `xxxTestOptions` has been removed
```

**Spec Pattern**:

```tsp
op test(
  @madeRequired(Versions.v2)
  param: string
): void;
```

**Breaking**: A previously optional parameter on `*xxx.Test` becomes required: the parameter moves out of the options struct and into the method signature, breaking existing callers.

**Reason**: The parameter was changed from optional to required in the TypeSpec specification using `@madeRequired`.

**Resolution**: Cannot be resolved through client customizations.

## 16. Required to Optional Parameter Changes

**Changelog Pattern**:

```md
- Function `*xxx.Test` parameter(s) have been changed from `(string)` to `()`
- New field `Param` in struct `xxxTestOptions`
```

**Spec Pattern**:

```tsp
op test(
  @madeOptional(Versions.v2)
  param?: string
): void;
```

**Breaking**: A previously required parameter on `*xxx.Test` becomes optional: the parameter moves out of the method signature and into the options struct, breaking existing callers.

**Reason**: The parameter was changed from required to optional in the TypeSpec specification using `@madeOptional`.

**Resolution**: Cannot be resolved through client customizations.

## 17. Parameter Reordering

**Changelog Pattern**:

```md
- Function `*xxx.Test` parameter(s) have been changed from `(param1 string, param2 int32)` to `(param2 int32, param1 string)`
```

**Breaking**: The order of method parameters on `*xxx.Test` changes (the types/count stay the same), breaking existing positional call sites.

**Reason**: The order of the operation's parameters was changed in the TypeSpec specification.

**Resolution**:

Use client customization to restore the original parameter order with `@@override` and `reorderParameters`. List the parameter names in the desired (original) order:

```tsp
#suppress "experimental-feature" "using reorderParameters"
@@override(MyService.test, reorderParameters(MyService.test, #["param1", "param2"]));
```

See the [reorderParameters documentation](https://azure.github.io/typespec-azure/docs/howtos/generate-client-libraries/04method/#reorderparameters) for details.

## Breaking Changes That Can Be Accepted

All these breaking changes are caused by Go emitter or TypeSpec client generator updates rather than service specification changes. They will be released in a new major version for stable SDKs, except the last one about method parameter renaming (which is non-breaking in Go).

### 1. Optional Response Body Becomes a Named Pointer Field

**Changelog Pattern**:

Removal of an embedded response model field and addition of a named pointer field with the same name on the response struct (for example, `armconsumption` in [#28227](https://github.com/Azure/azure-sdk-for-go/pull/28227)):

```md
- Field `CreditSummary` of struct `CreditsClientGetResponse` has been removed
- Field `ReservationRecommendationDetailsModel` of struct `ReservationRecommendationDetailsClientGetResponse` has been removed
- Field `TagsResult` of struct `TagsClientGetResponse` has been removed
- New field `CreditSummary` in struct `CreditsClientGetResponse`
- New field `ReservationRecommendationDetailsModel` in struct `ReservationRecommendationDetailsClientGetResponse`
- New field `TagsResult` in struct `TagsClientGetResponse`
```

**Breaking**: Operations whose success responses include both a model body (e.g., `200`) and no body (e.g., `204`) replace the anonymously embedded model value (`CreditSummary`) with a named pointer field (`CreditSummary *CreditSummary`). Fields and methods of the model are no longer promoted onto the response struct.

**Reason**: Updated in `@azure-tools/typespec-go@0.20.0` ([Azure/typespec-azure#6197](https://github.com/Azure/typespec-azure/pull/6197)). Using a pointer lets callers distinguish an absent body (`nil`) from a body with zero-valued fields.

**Impact**: This corrects the previous SDK behavior for operations that can return an empty success response.

**Resolution**: Accept these breaking changes.

**Migration Guide**: Check the named pointer field for `nil` before reading fields on the response model.

For example:

Previous code:

```go
res, err := clientFactory.NewCreditsClient().Get(ctx, "1234:5678", "2468", nil)
if err != nil {
	log.Fatalf("failed to finish the request: %v", err)
}
if res.Properties != nil {
	// ...
}
```

New code:

```go
res, err := clientFactory.NewCreditsClient().Get(ctx, "1234:5678", "2468", nil)
if err != nil {
	log.Fatalf("failed to finish the request: %v", err)
}
if res.CreditSummary != nil && res.CreditSummary.Properties != nil {
	// ...
}
```

### 2. OASIS Repeatability Headers Removed from Operation Options

**Changelog Pattern**:

Removal of `RepeatabilityFirstSent` and `RepeatabilityRequestID` fields from operation options structs (for example, `armquota` in [#28278](https://github.com/Azure/azure-sdk-for-go/pull/28278)):

```md
- Field `RepeatabilityFirstSent`, `RepeatabilityRequestID` of struct `IncomingQuotaTransfersClientBeginApproveOptions` has been removed
- Field `RepeatabilityFirstSent`, `RepeatabilityRequestID` of struct `IncomingQuotaTransfersClientRejectOptions` has been removed
- Field `RepeatabilityFirstSent`, `RepeatabilityRequestID` of struct `TransfersClientCancelOptions` has been removed
```

**Breaking**: Callers can no longer set `RepeatabilityFirstSent` or `RepeatabilityRequestID` on generated operation options structs.

**Reason**: Updated in `@azure-tools/typespec-go@0.20.0` ([Azure/typespec-azure#6244](https://github.com/Azure/typespec-azure/pull/6244)). The generated client now sets `Repeatability-Request-ID` to a new UUID and `Repeatability-First-Sent` to the current time automatically.

**Impact**: This corrects the previous SDK behavior so callers do not need to manage OASIS repeatability headers manually.

**Resolution**: Accept these breaking changes.

**Migration Guide**: Remove `RepeatabilityFirstSent` and `RepeatabilityRequestID` assignments from the options struct and let the SDK set the headers automatically.

For example:

Previous code:

```go
poller, err := clientFactory.NewIncomingQuotaTransfersClient("aaaaaaaa-bbbb-cccc-dddd-000000000002").BeginApprove(ctx, "Microsoft.Compute", "eastus", "12345678-1234-1234-1234-1234567890ab", "abc123", &armquota.IncomingQuotaTransfersClientBeginApproveOptions{
	RepeatabilityFirstSent: to.Ptr(time.Now().UTC()),
	RepeatabilityRequestID: to.Ptr("11111111-2222-3333-4444-555555555555"),
	Body: &armquota.IncomingQuotaTransferApproveRequest{
		Comment: to.Ptr("Approved by capacity team."),
	},
})
```

New code:

```go
poller, err := clientFactory.NewIncomingQuotaTransfersClient("aaaaaaaa-bbbb-cccc-dddd-000000000002").BeginApprove(ctx, "Microsoft.Compute", "eastus", "12345678-1234-1234-1234-1234567890ab", "abc123", &armquota.IncomingQuotaTransfersClientBeginApproveOptions{
	Body: &armquota.IncomingQuotaTransferApproveRequest{
		Comment: to.Ptr("Approved by capacity team."),
	},
})
```

### 3. Friendly-Name Template Models Honor Source `@clientName`

**Changelog Pattern**:

Renaming of template-derived models such as ARM `*ListResult` and `*TagsUpdate` structs, along with their response fields and method parameters (for example, `armappservice` in [#28278](https://github.com/Azure/azure-sdk-for-go/pull/28278), and `armazurestackhci` and `armdigitalassets` in [#28227](https://github.com/Azure/azure-sdk-for-go/pull/28227)):

```md
- Function `*AIGatewaysClient.Patch` parameter(s) have been changed from `(ctx context.Context, resourceGroupName string, name string, properties AiGatewayTagsUpdate, options *AIGatewaysClientPatchOptions)` to `(ctx context.Context, resourceGroupName string, name string, properties AIGatewayTagsUpdate, options *AIGatewaysClientPatchOptions)`
- Struct `AiGatewayListResult` has been removed
- Struct `AiGatewayTagsUpdate` has been removed
- Field `AiGatewayListResult` of struct `AIGatewaysClientListByResourceGroupResponse` has been removed
- Field `AiGatewayListResult` of struct `AIGatewaysClientListBySubscriptionResponse` has been removed
- New struct `AIGatewayListResult`
- New struct `AIGatewayTagsUpdate`
- New anonymous field `AIGatewayListResult` in struct `AIGatewaysClientListByResourceGroupResponse`
- New anonymous field `AIGatewayListResult` in struct `AIGatewaysClientListBySubscriptionResponse`
```

**Breaking**: Template-derived models (such as `AiGatewayListResult` → `AIGatewayListResult`, `AiGatewayTagsUpdate` → `AIGatewayTagsUpdate`, `EdgeMachineGpuJobListResult` → `EdgeMachineGPUJobListResult`, and `ZkpRollupListResult` → `ZKPRollupListResult`) are renamed to match the source model's `@clientName`, breaking direct references to the old type names and embedded response fields.

**Reason**: Updated in `@azure-tools/typespec-client-generator-core@0.75.0` ([Azure/typespec-azure#6069](https://github.com/Azure/typespec-azure/pull/6069)). Source-backed `@friendlyName` templates now resolve using the source type's scoped `@clientName` override instead of the uncustomized TypeSpec name.

**Impact**: Low impact because derived list-result and tags-update models now match the resource's Go client name consistently.

**Resolution**: Accept these breaking changes.

**Migration Guide**: Update references to the renamed model structs and embedded list-result fields.

For example:

Previous code:

```go
res, err := clientFactory.NewAIGatewaysClient().Patch(ctx, "rg1", "myGateway", armappservice.AiGatewayTagsUpdate{
	Tags: map[string]*string{
		"env": to.Ptr("prod"),
	},
}, nil)
```

New code:

```go
res, err := clientFactory.NewAIGatewaysClient().Patch(ctx, "rg1", "myGateway", armappservice.AIGatewayTagsUpdate{
	Tags: map[string]*string{
		"env": to.Ptr("prod"),
	},
}, nil)
```

### 4. Literal Array Property Changed from Pointer Slice to Value Slice

**Changelog Pattern**:

Type change of a constant literal array field from a pointer slice to a value slice (for example, `armdatabox` in [#27986](https://github.com/Azure/azure-sdk-for-go/pull/27986)):

```md
- Type of `Preferences.StorageAccountAccessTierPreferences` has been changed from `[]*string` to `[]string`
```

**Breaking**: A struct field representing an array of literal values changes from a slice of pointers (`[]*string`) to a slice of values (`[]string`), breaking callers that construct or read pointer elements.

**Reason**: Updated in `@azure-tools/typespec-go@0.17.5` ([Azure/typespec-azure#5583](https://github.com/Azure/typespec-azure/pull/5583)). Arrays of literal values now use their underlying Go element type as constant value slices.

**Impact**: This corrects the previous SDK behavior for literal array properties.

**Resolution**: Accept these breaking changes.

**Migration Guide**: Pass and read plain values instead of pointers in the slice.

For example:

Previous code:

```go
prefs := armdatabox.Preferences{
	StorageAccountAccessTierPreferences: []*string{to.Ptr("Archive")},
}
```

New code:

```go
prefs := armdatabox.Preferences{
	StorageAccountAccessTierPreferences: []string{"Archive"},
}
```

### 5. Literal `Content-Type` Response Header Omitted from Modeled Responses

**Changelog Pattern**:

Removal of the `ContentType` field from a modeled response struct (for example, `armpeering` in [#27397](https://github.com/Azure/azure-sdk-for-go/pull/27397)):

```md
- Field `ContentType` of struct `ManagementClientCheckServiceProviderAvailabilityResponse` has been removed
```

**Breaking**: The `ContentType *string` field is removed from response structs for modeled responses, breaking callers that read `res.ContentType`.

**Reason**: Updated in `@azure-tools/typespec-go@0.14.0`. Literal `Content-Type` headers on modeled responses are wire-protocol metadata and are no longer emitted on response envelopes by default.

**Impact**: Low impact since callers rarely inspect literal `Content-Type` values on typed JSON responses.

**Resolution**: Accept these breaking changes.

**Migration Guide**: Remove unused references to `res.ContentType`, or capture the raw HTTP response with `policy.WithCaptureResponse` if you need the header value.

For example:

Previous code:

```go
res, err := clientFactory.NewManagementClient().CheckServiceProviderAvailability(ctx, input, nil)
if err != nil {
	log.Fatalf("failed to finish the request: %v", err)
}
contentType := res.ContentType
```

New code:

```go
var rawResp *http.Response
ctx = policy.WithCaptureResponse(ctx, &rawResp)
res, err := clientFactory.NewManagementClient().CheckServiceProviderAvailability(ctx, input, nil)
if err != nil {
	log.Fatalf("failed to finish the request: %v", err)
}
contentType := rawResp.Header.Get("Content-Type")
```

### 6. Unintended Sub-Client Accessor Methods Removed from ARM Clients

**Changelog Pattern**:

Removal of a `New*Client` accessor method on an ARM client struct (for example, `armservicegroups` in [#26944](https://github.com/Azure/azure-sdk-for-go/pull/26944) and `armserialconsole` in [#27025](https://github.com/Azure/azure-sdk-for-go/pull/27025)):

```md
- Function `*ManagementClient.NewClient` has been removed
```

**Breaking**: A sub-client accessor method on an ARM client is removed, breaking callers that created another client through that accessor instead of `ClientFactory` or the standalone constructor.

**Reason**: Updated in `@azure-tools/typespec-go@0.13.0`. ARM packages expose clients through `ClientFactory` and package-level `New*Client` constructors, so the emitter stopped emitting unintended sub-client accessor methods on ARM clients.

**Impact**: Low impact because ARM callers normally create clients from `ClientFactory` or package constructors.

**Resolution**: Accept these breaking changes.

**Migration Guide**: Create the client from `ClientFactory` (or call its package-level constructor directly) instead of calling the removed accessor on another client.

For example:

Previous code:

```go
managementClient, err := armservicegroups.NewManagementClient(cred, nil)
if err != nil {
	log.Fatalf("failed to create client: %v", err)
}
client := managementClient.NewClient()
```

New code:

```go
clientFactory, err := armservicegroups.NewClientFactory(cred, nil)
if err != nil {
	log.Fatalf("failed to create client factory: %v", err)
}
client := clientFactory.NewClient()
```

### 7. Method Parameter Renamed to Avoid Local Variable Collision

**Changelog Pattern**:

Parameter-name-only changes on client methods where a parameter gains a `Param` suffix while its type and position stay unchanged (for example, `armdatafactory` and `armautomation` in [#28227](https://github.com/Azure/azure-sdk-for-go/pull/28227)):

```md
- Function `*FactoriesClient.GetDataPlaneAccess` parameter(s) have been changed from `(ctx context.Context, resourceGroupName string, factoryName string, policy UserAccessPolicy, options *FactoriesClientGetDataPlaneAccessOptions)` to `(ctx context.Context, resourceGroupName string, factoryName string, policyParam UserAccessPolicy, options *FactoriesClientGetDataPlaneAccessOptions)`
- Function `*ActivityClient.Get` parameter(s) have been changed from `(ctx context.Context, resourceGroupName string, automationAccountName string, moduleName string, activityName string, options *ActivityClientGetOptions)` to `(ctx context.Context, resourceGroupName string, automationAccountName string, moduleNameParam string, activityName string, options *ActivityClientGetOptions)`
```

**Breaking**: Reported under Breaking Changes by the changelog generator (`eng/tools/generator/changelog`), even though Go passes arguments positionally and does not break callers when only a parameter name changes.

**Reason**: Updated in `@azure-tools/typespec-go@0.20.0` ([Azure/typespec-azure#6291](https://github.com/Azure/typespec-azure/pull/6291)). The emitter renames parameters that collide with imported package names or generated local variable names (such as `policy` or `moduleName`).

**Impact**: No impact on Go callers and does not require a new major version.

**Resolution**: Accept these changelog entries; no caller code changes are required.
