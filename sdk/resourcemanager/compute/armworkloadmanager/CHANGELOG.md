# Release History

## 0.2.0 (2026-12-03)
### Breaking Changes

- Field `Location`, `Tags` of struct `Capability` has been removed
- Field `EffectiveVersion` of struct `CapabilityProperties` has been removed
- Field `Tags` of struct `CapabilityUpdate` has been removed
- Field `Location`, `Tags` of struct `RuntimeBinding` has been removed
- Field `Tags` of struct `RuntimeBindingUpdate` has been removed
- Field `Location`, `Tags` of struct `RuntimeLink` has been removed
- Field `Tags` of struct `RuntimeLinkUpdate` has been removed

### Features Added

- New value `CapabilityKindPodSnapshotRestore` added to enum type `CapabilityKind`
- New value `EgressModeServiceManaged` added to enum type `EgressMode`
- New enum type `CapabilityState` with values `CapabilityStateFailed`, `CapabilityStatePending`, `CapabilityStateReady`
- New enum type `DependencyState` with values `DependencyStateFailed`, `DependencyStateInProgress`, `DependencyStateNotRequested`, `DependencyStatePending`, `DependencyStateSucceeded`
- New enum type `RuntimeOwnership` with values `RuntimeOwnershipCreated`, `RuntimeOwnershipReferenced`
- New enum type `RuntimeState` with values `RuntimeStateFailed`, `RuntimeStatePending`, `RuntimeStateProvisioning`, `RuntimeStateReady`
- New enum type `SystemAssignedServiceIdentityType` with values `SystemAssignedServiceIdentityTypeNone`, `SystemAssignedServiceIdentityTypeSystemAssigned`
- New enum type `WorkloadSpaceState` with values `WorkloadSpaceStateDeleting`, `WorkloadSpaceStateFailed`, `WorkloadSpaceStatePendingConfiguration`, `WorkloadSpaceStateReady`
- New struct `AggregateOperationStatus`
- New struct `CapabilityDependencyStatus`
- New struct `CapabilitySetting`
- New struct `DependencyStatus`
- New struct `SystemAssignedServiceIdentity`
- New field `Message`, `Settings`, `State` in struct `CapabilityProperties`
- New field `Settings` in struct `CapabilityUpdateProperties`
- New field `Message`, `Ownership`, `State` in struct `ManagedRuntimeBindingProperties`
- New field `Message`, `Ownership`, `State` in struct `ReferencedRuntimeBindingProperties`
- New field `Message`, `Ownership`, `State` in struct `RuntimeBindingProperties`
- New field `Message`, `State`, `SubnetResourceID` in struct `RuntimeLinkProperties`
- New field `Identity` in struct `WorkloadSpace`
- New field `OperationStatus`, `State` in struct `WorkloadSpaceProperties`
- New field `Identity` in struct `WorkloadSpaceUpdate`


## 0.1.0 (2026-10-19)
### Other Changes

The package of `github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/compute/armworkloadmanager` is using our [next generation design principles](https://azure.github.io/azure-sdk/general_introduction.html).

To learn more, please refer to our documentation [Quick Start](https://aka.ms/azsdk/go/mgmt).
