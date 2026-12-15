// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

// Package azcosmos implements the client to interact with the Azure Cosmos DB SQL API.
//
// # Getting started
//
// The package Example shows a complete first run: it signs in with Microsoft Entra ID, then
// writes, reads, replaces, queries and deletes an item. The module README's "Quick start"
// covers installation, platform requirements, and the Azure setup that example assumes.
//
// # Status
//
// This is the v2 major version of the module and it is a preview: the API is provisional and can
// change before a stable release. The v2 surface is being assembled incrementally so that it can
// be reviewed as it lands. The preview covers the error and response model, partition keys, client
// construction, and creating, reading, replacing, upserting, deleting, and patching single items,
// database and container lifecycle operations, transactional batches, ReadMany, and retained
// query and change-feed paging.
//
// Go 1.27 or later is required. Item writes accept models using encoding/json and model JSON hooks.
// ItemResponse.IntoModel decodes response bodies; generic query pagers decode each result as T.
// Use json.RawMessage for pre-encoded write payloads instead of plain []byte.
//
// QueryItemsPager supports logical-partition, hierarchical-prefix, and full-container scopes.
// Defer its Close method when stopping early. ContinuationToken captures resumable progress
// separately from paging; not every native query plan supports a checkpoint.
//
// ChangeFeedPager reads LatestVersion or AllVersionsAndDeletes changes from an explicit scope
// and initial position. Empty and HTTP 304 pages remain pollable. Items decode each change's
// current image, optional previous image, and metadata as the caller's type. Defer Close; ContinuationToken
// snapshots delivered progress independently of application acknowledgement.
//
// v2 replaces the v1 pure-Go implementation with a binding to the shared Rust Cosmos driver, so
// that routing, retries, session handling, failover behavior and query fan-out are consistent
// across the Cosmos DB SDKs.
//
// # Options and lifetime
//
// OperationOptions applies at runtime, client, and request scope, with requests taking precedence.
// Rust owns resolution and supported environment overrides; defaults are fixed at construction.
// Clients without an explicit Runtime use a process-wide runtime and share native account caches.
// Client.Close closes only that client; Runtime.Close releases ownership without closing attached clients.
// Context cancellation stops waiting, not submitted native work; writes may still commit.
// Close waits for native work to finish, including operations whose callers stopped waiting.
// Both account constructors and both NewContainer factories take context first and resolve
// account or container metadata before returning success. NewDatabase remains local.
//
// # Advanced availability
//
// The native driver owns per-partition automatic failover and circuit-breaker routing; read
// hedging is configured through OperationOptions. See the module README's "Advanced availability"
// section for applicability, environment configuration, initialization timing, and diagnostics.
//
// # Response encoding
//
// Binary wire encoding is enabled by default; native code converts responses to text JSON.
// Set BinaryEncodingOptions.Disabled to true to disable binary wire encoding.
// ItemResponse.Value contains text JSON; QueryItemsResponse.Items contains decoded models.
package azcosmos
