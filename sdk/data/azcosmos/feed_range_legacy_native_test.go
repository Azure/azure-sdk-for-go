// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build !azcosmos_native_preview && cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

package azcosmos

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// TestNativeFeedRangeScopesRejectWithoutPreviewABI checks the build step itself: even if a caller
// got past the fail-fast support check, the legacy ABI must refuse to build a range-scoped request
// rather than drop the range and read the full container.
func TestNativeFeedRangeScopesRejectWithoutPreviewABI(t *testing.T) {
	value, err := NewFeedRange("", "40")
	require.NoError(t, err)
	scope := NewFeedScopeForFeedRange(value)

	query, err := newQueryRequest(NewQuery("SELECT * FROM c"), scope, nil)
	require.NoError(t, err)
	_, releaseQuery, queryStatus := buildNativeQueryRequest(&query, query.options.Operation, nil)
	defer releaseQuery()
	var queryErr *Error
	require.ErrorAs(t, statusError(queryStatus, nil, "building query"), &queryErr)
	require.Equal(t, 400, queryErr.StatusCode)
	require.Equal(t, 20353, queryErr.SubStatus)

	feed, err := newChangeFeedRequest(scope, NewChangeFeedStartFromBeginning(), nil)
	require.NoError(t, err)
	_, releaseFeed, feedStatus := buildNativeChangeFeedRequest(&feed, nil)
	defer releaseFeed()
	var feedErr *Error
	require.ErrorAs(t, statusError(feedStatus, nil, "building change feed"), &feedErr)
	require.Equal(t, 400, feedErr.StatusCode)
	require.Equal(t, 20353, feedErr.SubStatus)
}
