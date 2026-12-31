# Release History

## 2.3.3-beta.1 (Unreleased)

### Features Added

* Added `PossibleSnapshotFieldsValues`, `PossibleSnapshotStatusValues`, and `PossibleCompositionTypeValues` helpers to enumerate the values of the corresponding enum types.

### Breaking Changes

### Bugs Fixed

* Methods and pagers no longer panic when a response doesn't include a `Sync-Token` header. The response's `SyncToken` is empty instead ([#27978](https://github.com/Azure/azure-sdk-for-go/issues/27978)).
* `BeginCreateSnapshot` now returns the key and label of each filter in `Snapshot.Filters` ([#27979](https://github.com/Azure/azure-sdk-for-go/issues/27979)).

### Other Changes

## 2.3.2 (2026-12-10)

### Bugs Fixed

* `NewListSettingsPager` and `NewListRevisionsPager` now send `SettingSelector.AcceptDateTime` as the `Accept-Datetime` header instead of the `after` query parameter. `NewCheckSettingsPager` and `NewListSettingsForSnapshotPager` now send it on every page, and pagers follow only `rel="next"` links ([#27980](https://github.com/Azure/azure-sdk-for-go/issues/27980)).

## 2.3.1 (2026-11-19)

### Other Changes
* Improved Microsoft Entra ID authentication audience inference for additional App Configuration endpoint formats.
* Updated dependencies.

## 2.3.0 (2026-10-12)

### Features Added
* Added `Description` field to the `Setting` and `Snapshot` structs.
* Added `Description` field to `AddSettingOptions`, `SetSettingOptions`, and `BeginCreateSnapshotOptions`.
* Added `SettingFieldsDescription` and `SnapshotFieldsDescription` field selector constants.

### Bugs Fixed
* Fixed paging through settings, revisions, and snapshots when the service returns relative or absolute continuation URLs.

### Other Changes
* Updated to API version `2026-04-01`.
* Updated dependencies.
* Improved authentication for sovereign clouds when using a token credential. When `ClientOptions.Cloud` doesn't specify an audience, the client now infers it from the App Configuration endpoint.

## 2.2.0 (2026-04-14)

### Features Added
* Added new method `NewCheckSettingsPager` which can be used to check settings from the Azure App Configuration store using HEAD requests, returning only headers without the response body.
* Added internal pipeline policy to normalize (case-insensitive alphabetical) ordering of query parameters for deterministic request URLs.

## 2.1.0 (2026-02-06)

### Features Added

* Added support for sovereign clouds. [#25795](https://github.com/Azure/azure-sdk-for-go/pull/25795)

### Other Changes

* Added internal pipeline policy to handle audience error and surface up an improved error message. [#25795](https://github.com/Azure/azure-sdk-for-go/pull/25795)

## 2.0.0 (2025-10-15)

### Features Added

* Support assigning Tags and filtering by Tags
  * Added `Tags` field to `AddSettingOptions` and `SetSettingOptions` structs, enabling users to assign key-value metadata tags when creating or updating configuration settings.
  * Added `TagsFilter` field to `SettingSelector` struct, allowing retrieval of settings and revisions filtered by tags.

### Breaking Changes

* Changed `Tags` field type in `Setting` from `map[string]string` to `map[string]*string` to support null tag values and maintain compatibility with the Azure App Configuration service backend.

## 1.2.0 (2025-05-06)

### Other Changes
* Updated dependencies.

## 1.2.0-beta.1 (2024-06-11)

### Features Added
* Support ETag-per-page
  * Added field `MatchConditions` to `ListSettingsOptions` which allows specifying request conditions when iterating over pages of settings.
  * Added field `ETag` to `ListSettingsPageResponse` which contains the ETag for a page of configuration settings.

### Other Changes
* Updated dependencies.

## 1.1.0 (2024-01-17)

### Features Added
* Added support for [`Snapshots`](https://learn.microsoft.com/azure/azure-app-configuration/concept-snapshots).

### Other Changes
* Updated to latest version of `azcore`.
* Enabled spans for distributed tracing.

## 1.0.0 (2023-10-11)

### Bugs Fixed
* Check for a `Sync-Token` value before updating the cache.

### Other Changes
* Cleaned up docs and added examples.

## 0.6.0 (2023-09-20)

### Features Added
* Handle setting content type in `AddSetting` and `SetSetting` ([#19797](https://github.com/Azure/azure-sdk-for-go/issues/19797))
* Added type `SyncToken` for better type safety when handling Sync-Token header values.

### Breaking Changes
* Response types `ListRevisionsPage` and `ListSettingsPage` now have the suffix `Response` in their names.
* Method `UpdateSyncToken` on type `Client` has been replaced with `SetSyncToken`.
* Response types' `SyncToken` field type has changed from `*string` to `SyncToken`.

### Bugs Fixed
* Fixed an issue that could cause HTTP requests to fail with `http.StatusUnauthorized` in some cases.
* The pipeline policy for setting the `Sync-Token` header in HTTP requests now properly formats the value.
* The caching mechanism for `Sync-Token` values is now goroutine safe.

### Other Changes
* `NewClientFromConnectionString()` will return a more descriptive error message when parsing the connection string fails.

## 0.5.0 (2022-11-08)

### Breaking Changes
* Changed type of `OnlyIfChanged` and `OnlyIfUnchanged` option fields from `bool` to `*azcore.ETag`.

### Bugs Fixed
* `OnlyIfChanged` and `OnlyIfUnchanged` option fields have no effect
  ([#19297](https://github.com/Azure/azure-sdk-for-go/issues/19297))

## 0.4.3 (2022-10-31)

### Bugs Fixed
* Fixed missing host URL when iterating over pages.

### Other Changes
* Regenerated internal code with latest Autorest Go code generator.

## 0.4.2 (2022-10-20)

### Bugs Fixed
* Fixed a bug in `syncTokenPolicy` that could cause a panic in some conditions.

## 0.4.1 (2022-09-22)

### Features Added
* Added `NewListSettingsPager`.

## 0.4.0 (2022-05-18)

### Breaking Changes
* Moved to new location

## 0.3.1 (2022-05-12)

### Other Changes
* Update to latest `azcore`

## 0.3.0 (2022-05-10)

### Breaking Changes
* Changed argument semantics of `AddSetting`, `DeleteSetting`, `GetSetting`, `SetSetting`, and `SetReadOnly`.

## 0.2.0 (2022-04-20)

### Breaking Changes
* Upgraded to latest `azcore` which requires Go 1.18 or later.
* Renamed method `ListRevisions` to `NewListRevisionsPager` and removed `ListRevisionsPager` type.

### Other Changes
* Regenerated internal code with latest code generator.

### Bugs Fixed
* Fixed authentication in Germany West Central using connection string (#17424).

## 0.1.0 (2022-03-09)

### Features Added
* Initial release
