// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build !azcosmos_native_preview || !cgo || !((darwin && !ios && arm64) || (linux && !android && amd64))

package azcosmos

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFeedRangesRequireMatchingNativeExtension(t *testing.T) {
	page, err := newTestContainer(t).GetFeedRanges(t.Context(), nil)
	require.Zero(t, page)
	require.ErrorContains(t, err, "unpublished")
	response, err := newTestContainer(t).GetFeedRangeForPartitionKey(t.Context(), NewPartitionKeyString("synthetic"))
	require.Zero(t, response)
	require.ErrorContains(t, err, "unpublished")
}

// Scoped reads must fail loudly rather than widen to the full container when the native
// extension that carries the range is not present.
func TestScopedReadsRequireMatchingNativeExtension(t *testing.T) {
	value, err := NewFeedRange("", "40")
	require.NoError(t, err)
	scope := NewFeedScopeForFeedRange(value)
	container := newTestContainer(t)

	query := container.NewQueryItemsPager[json.RawMessage](NewQuery("SELECT * FROM c"), scope, nil)
	queryPage, err := query.NextPage(t.Context())
	require.Zero(t, queryPage)
	require.ErrorContains(t, err, "unpublished")
	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientError, cosmosErr.Code)
	require.NoError(t, query.Close())

	feed := container.NewChangeFeedPager[json.RawMessage](scope, NewChangeFeedStartFromBeginning(), nil)
	require.True(t, feed.More())
	feedPage, err := feed.NextPage(t.Context())
	require.Zero(t, feedPage)
	require.ErrorContains(t, err, "unpublished")
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientError, cosmosErr.Code)
	require.False(t, feed.More())
	require.NoError(t, feed.Close())
}
