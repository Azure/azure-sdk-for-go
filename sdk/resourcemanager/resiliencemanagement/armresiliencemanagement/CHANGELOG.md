# Release History

## 2.0.0-beta.1 (2026-12-24)
### Breaking Changes

- `BackupTypeLog`, `BackupTypeStreaming` from enum `BackupType` has been removed

### Features Added

- Package API version: Microsoft.AzureResilienceManagement to `2026-12-31-preview`.
- New value `BackupTypeFullDifferential`, `BackupTypeFullDifferentialAndLog`, `BackupTypeSnapshotAndLog` added to enum type `BackupType`
- New value `RecoveryResourceInclusionEligibilityUnsupported` added to enum type `RecoveryResourceInclusionEligibility`
- New value `ResourceInclusionDisabledReasonNotRecoverableInTargetLocations` added to enum type `ResourceInclusionDisabledReason`
- New value `ResourceProtectionSolutionTypeAzureBackupDataProtection`, `ResourceProtectionSolutionTypeAzureBackupRecoveryServices` added to enum type `ResourceProtectionSolutionType`
- New enum type `RestoreFilterType` with values `RestoreFilterTypeExclude`, `RestoreFilterTypeInclude`
- New function `*RecoveryPlanActionsClient.BeginFetchRecoveryPoints(ctx context.Context, serviceGroupName string, operationID string, recoveryPlanName string, options *RecoveryPlanActionsClientBeginFetchRecoveryPointsOptions) (*runtime.Poller[RecoveryPlanActionsClientFetchRecoveryPointsResponse], error)`
- New function `*RecoveryPlanActionsClient.BeginRestore(ctx context.Context, serviceGroupName string, operationID string, recoveryPlanName string, options *RecoveryPlanActionsClientBeginRestoreOptions) (*runtime.Poller[RecoveryPlanActionsClientRestoreResponse], error)`
- New function `*RecoveryPlanActionsClient.BeginValidateForRestore(ctx context.Context, serviceGroupName string, operationID string, recoveryPlanName string, options *RecoveryPlanActionsClientBeginValidateForRestoreOptions) (*runtime.Poller[RecoveryPlanActionsClientValidateForRestoreResponse], error)`
- New struct `CyberRecoveryRestoreReadinessStatus`
- New struct `FetchRecoveryPointsRequest`
- New struct `JobAdditionalDetail`
- New struct `RecoveryGroupsInput`
- New struct `RecoveryPlanRestoreContent`
- New struct `RecoveryResourcePolicySet`
- New struct `RecoveryResourcesInput`
- New struct `RestoreResourceFilter`
- New field `LatestRestoreReadinessStatus` in struct `CyberResiliencyPlanProperties`
- New field `AdditionalErrorDetails` in struct `JobErrorInfo`
- New field `AdditionalDetails` in struct `JobExtendedInfo`
- New field `RecoveryGroupID` in struct `RecoveryJobResourceProperties`


## 1.1.0-beta.1 (2026-11-11)
### Features Added

- New value `RecoveryPlanTypeCyberRecovery` added to enum type `RecoveryPlanType`
- New value `ResourceProtectionSolutionTypeAzureCosmosDB`, `ResourceProtectionSolutionTypeAzureNetAppFiles`, `ResourceProtectionSolutionTypeAzureServiceBus`, `ResourceProtectionSolutionTypeAzureStorageAccount`, `ResourceProtectionSolutionTypeAzureTemplate` added to enum type `ResourceProtectionSolutionType`
- New enum type `BackupType` with values `BackupTypeLog`, `BackupTypeSnapshot`, `BackupTypeStreaming`
- New enum type `CopyOptions` with values `CopyOptionsOverwrite`, `CopyOptionsSkip`
- New enum type `FaultEligibility` with values `FaultEligibilityEligible`, `FaultEligibilityIneligible`, `FaultEligibilityUnknown`
- New enum type `FaultIneligibleReason` with values `FaultIneligibleReasonRecoveryPlanNotConfigured`, `FaultIneligibleReasonResourceNotIncludedInRecoveryPlan`
- New enum type `ISODuration` with values `ISODurationPT15M`, `ISODurationPT1H`, `ISODurationPT24H`, `ISODurationPT4H`
- New enum type `RecoveryPointHealthStatus` with values `RecoveryPointHealthStatusAll`, `RecoveryPointHealthStatusHealthyAndUnknown`, `RecoveryPointHealthStatusHealthyOnly`
- New enum type `RecoveryPointPolicyType` with values `RecoveryPointPolicyTypeLatest`, `RecoveryPointPolicyTypeRandom`
- New enum type `RecoveryResourceInclusionEligibility` with values `RecoveryResourceInclusionEligibilityCanBeIncluded`, `RecoveryResourceInclusionEligibilityCannotBeIncluded`
- New enum type `RecoveryType` with values `RecoveryTypeAlternateLocation`, `RecoveryTypeCreateNewVM`, `RecoveryTypeRestoreAsDisks`, `RecoveryTypeRestoreAsFiles`
- New enum type `RegionalResiliencyStatus` with values `RegionalResiliencyStatusNotResilient`, `RegionalResiliencyStatusResilient`
- New enum type `ReplicationMode` with values `ReplicationModeActiveActive`, `ReplicationModeActivePassive`, `ReplicationModeNone`
- New enum type `ResiliencyType` with values `ResiliencyTypeCyberResiliency`, `ResiliencyTypeInfrastructureResiliency`
- New enum type `ResourceInclusionDisabledReason` with values `ResourceInclusionDisabledReasonResourceActiveActiveProtection`, `ResourceInclusionDisabledReasonResourceHighlyAvailable`
- New enum type `ResourceProtectionState` with values `ResourceProtectionStateNotProtected`, `ResourceProtectionStateProtected`, `ResourceProtectionStateUnknown`
- New enum type `TargetProvisioningMode` with values `TargetProvisioningModeExisting`
- New enum type `WorkloadType` with values `WorkloadTypeAzureFileShare`, `WorkloadTypeAzureVM`, `WorkloadTypeOracleInAzureVM`, `WorkloadTypeSAPASEInAzureVM`, `WorkloadTypeSAPHANAInAzureVM`, `WorkloadTypeSQLDatabaseInAzureVM`
- New function `*ClientFactory.NewRecoveryConfigProfilesClient() *RecoveryConfigProfilesClient`
- New function `*CyberResiliencyGroupProperties.GetRecoveryGroupResiliencyProperties() *RecoveryGroupResiliencyProperties`
- New function `*CyberResiliencyPlanProperties.GetRecoveryPlanResiliencyProperties() *RecoveryPlanResiliencyProperties`
- New function `*CyberResiliencyResourceProperties.GetRecoveryResourceResiliencyProperties() *RecoveryResourceResiliencyProperties`
- New function `*FileShareRecoveryConfig.GetWorkloadConfig() *WorkloadConfig`
- New function `*InfrastructureResiliencyGroupProperties.GetRecoveryGroupResiliencyProperties() *RecoveryGroupResiliencyProperties`
- New function `*InfrastructureResiliencyPlanProperties.GetRecoveryPlanResiliencyProperties() *RecoveryPlanResiliencyProperties`
- New function `*InfrastructureResiliencyResourceProperties.GetRecoveryResourceResiliencyProperties() *RecoveryResourceResiliencyProperties`
- New function `NewRecoveryConfigProfilesClient(credential azcore.TokenCredential, options *arm.ClientOptions) (*RecoveryConfigProfilesClient, error)`
- New function `*RecoveryConfigProfilesClient.BeginCreateOrUpdate(ctx context.Context, serviceGroupName string, recoveryPlanName string, recoveryConfigProfileName string, resource RecoveryConfigProfile, options *RecoveryConfigProfilesClientBeginCreateOrUpdateOptions) (*runtime.Poller[RecoveryConfigProfilesClientCreateOrUpdateResponse], error)`
- New function `*RecoveryConfigProfilesClient.BeginDelete(ctx context.Context, serviceGroupName string, recoveryPlanName string, recoveryConfigProfileName string, options *RecoveryConfigProfilesClientBeginDeleteOptions) (*runtime.Poller[RecoveryConfigProfilesClientDeleteResponse], error)`
- New function `*RecoveryConfigProfilesClient.Get(ctx context.Context, serviceGroupName string, recoveryPlanName string, recoveryConfigProfileName string, options *RecoveryConfigProfilesClientGetOptions) (RecoveryConfigProfilesClientGetResponse, error)`
- New function `*RecoveryConfigProfilesClient.NewListPager(serviceGroupName string, recoveryPlanName string, options *RecoveryConfigProfilesClientListOptions) *runtime.Pager[RecoveryConfigProfilesClientListResponse]`
- New function `*RecoveryConfigProfilesClient.BeginUpdate(ctx context.Context, serviceGroupName string, recoveryPlanName string, recoveryConfigProfileName string, properties RecoveryConfigProfile, options *RecoveryConfigProfilesClientBeginUpdateOptions) (*runtime.Poller[RecoveryConfigProfilesClientUpdateResponse], error)`
- New function `*RecoveryGroupResiliencyProperties.GetRecoveryGroupResiliencyProperties() *RecoveryGroupResiliencyProperties`
- New function `*RecoveryPlanResiliencyProperties.GetRecoveryPlanResiliencyProperties() *RecoveryPlanResiliencyProperties`
- New function `*RecoveryResourceResiliencyProperties.GetRecoveryResourceResiliencyProperties() *RecoveryResourceResiliencyProperties`
- New function `*ResourceAzureTemplateProtectionSetting.GetResourceBaseProtectionSolutionSetting() *ResourceBaseProtectionSolutionSetting`
- New function `*ResourceCosmosDBProtectionSetting.GetResourceBaseProtectionSolutionSetting() *ResourceBaseProtectionSolutionSetting`
- New function `*ResourceNetAppFilesProtectionSetting.GetResourceBaseProtectionSolutionSetting() *ResourceBaseProtectionSolutionSetting`
- New function `*ResourceServiceBusProtectionSetting.GetResourceBaseProtectionSolutionSetting() *ResourceBaseProtectionSolutionSetting`
- New function `*ResourceStorageAccountProtectionSetting.GetResourceBaseProtectionSolutionSetting() *ResourceBaseProtectionSolutionSetting`
- New function `*VMRecoveryConfig.GetWorkloadConfig() *WorkloadConfig`
- New function `*WorkloadConfig.GetWorkloadConfig() *WorkloadConfig`
- New struct `CyberResiliencyGroupProperties`
- New struct `CyberResiliencyPlanProperties`
- New struct `CyberResiliencyResourceProperties`
- New struct `EffectiveConfiguration`
- New struct `FileShareRecoveryConfig`
- New struct `InfrastructureResiliencyGroupProperties`
- New struct `InfrastructureResiliencyPlanProperties`
- New struct `InfrastructureResiliencyResourceProperties`
- New struct `ProtectedItemDetails`
- New struct `RecoveryConfigProfile`
- New struct `RecoveryConfigProfileAssociation`
- New struct `RecoveryConfigProfileListResult`
- New struct `RecoveryConfigProfileProperties`
- New struct `RecoveryPointPolicy`
- New struct `RegionalObjectives`
- New struct `ResourceAzureTemplateProtectionSetting`
- New struct `ResourceCosmosDBProtectionSetting`
- New struct `ResourceNetAppFilesProtectionSetting`
- New struct `ResourceServiceBusProtectionSetting`
- New struct `ResourceStorageAccountProtectionSetting`
- New struct `TargetEnvironment`
- New struct `TargetResourceSpec`
- New struct `TargetScope`
- New struct `UnifiedResilienceItemRegionalResiliencyPosture`
- New struct `VMRecoveryConfig`
- New field `FaultEligibility`, `FaultIneligibleReason` in struct `DrillResourceProperties`
- New field `RecoveryTimeObjective` in struct `DrillRunProperties`
- New field `RegionalObjectives`, `RequireRegionalResiliency` in struct `GoalAssignmentProperties`
- New field `RegionalResiliency` in struct `GoalResourceProperties`
- New field `RegionalResiliency` in struct `GoalsData`
- New field `LastRunRecoveryTimeActual` in struct `LastRunProperties`
- New field `ResiliencyGroupProperties` in struct `RecoveryGroupProperties`
- New field `ResiliencyPlanProperties` in struct `RecoveryPlanProperties`
- New field `InclusionDisabledReasons`, `ResiliencyResourceProperties` in struct `RecoveryResourceProperties`
- New field `AdvisorRegionalRecommendationID`, `FaultEligibility`, `FaultIneligibleReason`, `RegionalResiliencyStatus`, `ReplicationMode` in struct `RegionalDrillResourceProperties`
- New field `ReplicationMode` in struct `ResourceProtectionSolutionSettings`
- New field `RegionalResiliency` in struct `UnifiedResilienceItemResiliencyPosture`
- New field `FaultEligibility`, `FaultIneligibleReason` in struct `ZonalDrillResourceProperties`


## 1.0.0 (2026-10-07)
### Breaking Changes

- Type of `DrillResource.Properties` has been changed from `*DrillResourceProperties` to `DrillResourcePropertiesClassification`
- `UsagePlanTypeBasic` from enum `UsagePlanType` has been removed
- Enum `GoalAssignmentType` has been removed
- Enum `GoalType` has been removed
- Enum `IsoDuration` has been removed
- Enum `MembershipType` has been removed
- Enum `RequirementSelected` has been removed
- Enum `ResilienceHealthStatus` has been removed
- Enum `UnifiedResilienceItemRequirementSelected` has been removed
- Function `*ClientFactory.NewGoalTemplatesClient` has been removed
- Function `NewGoalTemplatesClient` has been removed
- Function `*GoalTemplatesClient.BeginCreateOrUpdate` has been removed
- Function `*GoalTemplatesClient.BeginDelete` has been removed
- Function `*GoalTemplatesClient.Get` has been removed
- Function `*GoalTemplatesClient.NewListPager` has been removed
- Function `*GoalTemplatesClient.BeginUpdate` has been removed
- Struct `GoalTemplate` has been removed
- Struct `GoalTemplateListResult` has been removed
- Struct `GoalTemplateProperties` has been removed
- Struct `RecommendationsData` has been removed
- Struct `RecommendationsHighAvailabilityData` has been removed
- Struct `ServiceGroupMembership` has been removed
- Field `ActivePhysicalZones`, `AdvisorHaRecommendationID`, `HaStatus`, `RecoveryPhysicalZones` of struct `DrillResourceProperties` has been removed
- Field `GoalAssignmentType`, `GoalTemplateID` of struct `GoalAssignmentProperties` has been removed
- Field `DisasterRecoveryAttestationStatus`, `DisasterRecoveryGoalParticipation`, `ExclusionReasonForDisasterRecoveryGoals`, `ExclusionReasonForHighAvailabilityGoals`, `HighAvailabilityAttestationStatus`, `HighAvailabilityGoalParticipation`, `ServiceGroupMemberships`, `UserConfirmationForHighAvailability` of struct `GoalResourceProperties` has been removed
- Field `RegionalRecoveryPointEstimatedInMinutes`, `RegionalRecoveryPointObjectiveInMinutes`, `RegionalRecoveryPointObjectiveStatus`, `RegionalRecoveryTimeActualInMinutes`, `RegionalRecoveryTimeObjectiveInMinutes`, `RegionalRecoveryTimeObjectiveStatus`, `RequireDisasterRecovery`, `RequireHighAvailability`, `TemplateID` of struct `GoalsData` has been removed
- Field `DiscoveryRuleID` of struct `HealthModelMonitoringProperties` has been removed
- Field `ServiceLevelObjectiveResourceID` of struct `ServiceLevelResource` has been removed
- Field `Recommendations` of struct `UnifiedResilienceItemProperties` has been removed

### Features Added

- New function `*DrillResourceProperties.GetDrillResourceProperties() *DrillResourceProperties`
- New function `*RegionalDrillResourceProperties.GetDrillResourceProperties() *DrillResourceProperties`
- New function `*ZonalDrillResourceProperties.GetDrillResourceProperties() *DrillResourceProperties`
- New struct `GoalAssignmentPropertiesOfDrill`
- New struct `RegionalDrillResourceProperties`
- New struct `UnifiedResilienceItemBillingInfo`
- New struct `UnifiedResilienceItemGoalRequirement`
- New struct `UnifiedResilienceItemResiliencyPosture`
- New struct `UnifiedResilienceItemZonalResiliencyPosture`
- New struct `ZonalDrillResourceProperties`
- New field `DrillRbacOnGoalAssignment`, `GoalAssignment`, `HealthModelAssociatedWithServiceGroup`, `RbacNeededForDrillOnGoalAssignment`, `RecoveryPlan` in struct `AttentionReason`
- New field `GoalAssignmentProperties` in struct `DrillProperties`
- New field `GoalAssignmentProperties` in struct `DrillUpdateProperties`
- New field `ZonalResiliency` in struct `GoalsData`
- New field `HealthModelID` in struct `HealthModelMonitoringProperties`
- New field `GoalAssignmentProperties` in struct `RegionalDrillProperties`
- New field `BillingInfo`, `ResiliencyPosture` in struct `UnifiedResilienceItemProperties`
- New field `GoalAssignmentProperties` in struct `ZonalDrillProperties`


## 0.2.0 (2026-09-23)
### Breaking Changes

- Function `*DrillRunsClient.BeginFailOver` parameter(s) have been changed from `(ctx context.Context, serviceGroupName string, operationID string, drillName string, drillRunName string, body DrillRunFailoverRequest, options *DrillRunsClientBeginFailOverOptions)` to `(ctx context.Context, serviceGroupName string, operationID string, drillName string, drillRunName string, options *DrillRunsClientBeginFailOverOptions)`
- Type of `GoalResourceProperties.UserConfirmationForHighAvailability` has been changed from `[]*UserConfirmationForHighAvailabilityItem` to `[]*UserConfirmationItem`
- Struct `ManagedOnBehalfOfConfiguration` has been removed
- Struct `MoboBrokerResource` has been removed
- Struct `UserConfirmationForHighAvailabilityItem` has been removed
- Field `ManagedOnBehalfOfConfiguration` of struct `DrillProperties` has been removed
- Field `ManagedOnBehalfOfConfiguration` of struct `RegionalDrillProperties` has been removed
- Field `ManagedOnBehalfOfConfiguration` of struct `ZonalDrillProperties` has been removed

### Features Added

- New value `ProvisioningStateNeedsAttention` added to enum type `ProvisioningState`
- New enum type `DrillReportFinalizationState` with values `DrillReportFinalizationStateFinalized`, `DrillReportFinalizationStateNotFinalized`
- New enum type `DrillReportFormat` with values `DrillReportFormatHTML`
- New enum type `DrillReportGenerationStatus` with values `DrillReportGenerationStatusFailed`, `DrillReportGenerationStatusInProgress`, `DrillReportGenerationStatusNotStarted`, `DrillReportGenerationStatusSucceeded`
- New enum type `DrillRunTasks` with values `DrillRunTasksFailover`, `DrillRunTasksFailoverReverse`, `DrillRunTasksReprotect`, `DrillRunTasksReprotectReverse`
- New enum type `ResourceFeasibilityReviewStatus` with values `ResourceFeasibilityReviewStatusFlagged`, `ResourceFeasibilityReviewStatusNotApplicable`, `ResourceFeasibilityReviewStatusPassed`, `ResourceFeasibilityReviewStatusUnavailable`
- New enum type `ResourceFeasibilityReviewType` with values `ResourceFeasibilityReviewTypeSKUCapacity`
- New enum type `SliType` with values `SliTypeAvailability`, `SliTypeLatency`
- New enum type `SliTypeMatchState` with values `SliTypeMatchStateMatched`, `SliTypeMatchStateMismatched`
- New function `*DrillRunsClient.BeginGenerateReport(ctx context.Context, serviceGroupName string, operationID string, drillName string, drillRunName string, options *DrillRunsClientBeginGenerateReportOptions) (*runtime.Poller[DrillRunsClientGenerateReportResponse], error)`
- New function `*DrillRunsClient.BeginListReportDownloadURL(ctx context.Context, serviceGroupName string, operationID string, drillName string, drillRunName string, body ListReportDownloadURLRequest, options *DrillRunsClientBeginListReportDownloadURLOptions) (*runtime.Poller[DrillRunsClientListReportDownloadURLResponse], error)`
- New function `*ResourceCrossZoneVMRecoveryProtectionSetting.GetResourceBaseProtectionSolutionSetting() *ResourceBaseProtectionSolutionSetting`
- New struct `DrillReportSummary`
- New struct `DrillRunReprotectRequest`
- New struct `HealthModelMonitoringProperties`
- New struct `ListReportDownloadURLRequest`
- New struct `ListReportDownloadURLResponse`
- New struct `ReportStageStatus`
- New struct `ResiliencyProperties`
- New struct `ResourceCrossZoneVMRecoveryProtectionSetting`
- New struct `ResourceFeasibilityReview`
- New struct `SKUDetails`
- New struct `SliAttentionStatus`
- New struct `SliMonitoringProperties`
- New struct `SliSelection`
- New struct `UserConfirmationItem`
- New field `DiscoveryRuleExists`, `DrillRbacOnHealthModel`, `DrillRbacOnSli`, `HealthModelExists`, `MonitoringSourceNotConfigured`, `RbacNeededForDrillOnHealthModel`, `SliAttentionStatuses` in struct `AttentionReason`
- New field `HealthModelMonitoringProperties`, `SliMonitoringProperties` in struct `DrillProperties`
- New field `Report` in struct `DrillRunProperties`
- New field `Body` in struct `DrillRunsClientBeginFailOverOptions`
- New field `Body` in struct `DrillRunsClientBeginReprotectOptions`
- New field `HealthModelMonitoringProperties`, `SliMonitoringProperties` in struct `DrillUpdateProperties`
- New field `RequireZonalResiliency` in struct `GoalAssignmentProperties`
- New field `ZonalResiliency` in struct `GoalResourceProperties`
- New field `ResourceFeasibilityReviews` in struct `OperationQualificationDetails`
- New field `HealthModelMonitoringProperties`, `SliMonitoringProperties` in struct `RegionalDrillProperties`
- New field `OperationName` in struct `ValidateForExecutionProperties`
- New field `HealthModelMonitoringProperties`, `SliMonitoringProperties` in struct `ZonalDrillProperties`


## 0.1.0 (2026-06-17)
### Other Changes

The package of `github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resiliencemanagement/armresiliencemanagement` is using our [next generation design principles](https://azure.github.io/azure-sdk/general_introduction.html).

To learn more, please refer to our documentation [Quick Start](https://aka.ms/azsdk/go/mgmt).