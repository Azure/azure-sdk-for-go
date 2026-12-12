// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && ((darwin && !ios && arm64) || (linux && !android && (amd64 || arm64)))

package azcosmos

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// Native 0.4.0 rejects a request that carries both a logical partition key and EPK bounds, so a
// partition-scoped feed must keep its identity in the key and leave feed_range unset.
func TestNativePartitionScopeUsesKeyNotFeedRange(t *testing.T) {
	for _, tt := range []struct {
		name string
		key  PartitionKey
		want []nativePartitionKeyComponent
	}{
		{"logical", NewPartitionKeyString("tenant"), []nativePartitionKeyComponent{{kind: nativeKindString, stringValue: "tenant"}}},
		{"hierarchical prefix", NewPartitionKeyString("tenant").AppendNumber(7), []nativePartitionKeyComponent{
			{kind: nativeKindString, stringValue: "tenant"}, {kind: nativeKindNumber, numberValue: 7}}},
		{"explicit null", NewPartitionKeyNull(), []nativePartitionKeyComponent{{kind: nativeKindNull}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			query, err := newQueryRequest(NewQuery("SELECT * FROM c WHERE c.id = 'a'"), NewFeedScopeForPartitionKey(tt.key), nil)
			require.NoError(t, err)
			scope, err := inspectNativePartitionScopedQuery(&query)
			require.NoError(t, err)
			require.Equal(t, tt.want, scope.components)
			require.False(t, scope.hasHandle)
			require.False(t, scope.hasFeedRange, "bounds and a partition key are mutually exclusive")

			feed, err := newChangeFeedRequest(NewFeedScopeForPartitionKey(tt.key), NewChangeFeedStartFromBeginning(), nil)
			require.NoError(t, err)
			scope, err = inspectNativePartitionScopedChangeFeed(&feed)
			require.NoError(t, err)
			require.Equal(t, tt.want, scope.components)
			require.False(t, scope.hasHandle)
			require.False(t, scope.hasFeedRange, "bounds and a partition key are mutually exclusive")
		})
	}
}

func TestNativeFullScopeCarriesNoKeyOrFeedRange(t *testing.T) {
	query, err := newQueryRequest(NewQuery("SELECT * FROM c"), NewFeedScopeForFullContainer(), nil)
	require.NoError(t, err)
	scope, err := inspectNativePartitionScopedQuery(&query)
	require.NoError(t, err)
	require.Equal(t, nativePartitionScope{}, scope)

	feed, err := newChangeFeedRequest(NewFeedScopeForFullContainer(), NewChangeFeedStartFromBeginning(), nil)
	require.NoError(t, err)
	scope, err = inspectNativePartitionScopedChangeFeed(&feed)
	require.NoError(t, err)
	require.Equal(t, nativePartitionScope{}, scope)
}

// The native 0.4.0 driver rejects cursor request ABI version 1, so Go has to take the version from
// the linked driver's initializer rather than assume one.
func TestNativeCursorRequestABIVersion(t *testing.T) {
	abi := inspectNativeCursorRequestABI()
	require.EqualValues(t, 2, abi.abiVersion)
	require.EqualValues(t, 280, abi.structSize)
	require.Equal(t, abi.structSize, abi.goSize, "the Go view of the struct must match the size the driver stamps")
}
