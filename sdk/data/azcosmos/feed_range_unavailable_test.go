// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build !cgo || !((darwin && !ios && arm64) || (linux && !android && (amd64 || arm64)))

package azcosmos

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestFeedRangesRequireNativeDriver(t *testing.T) {
	page, err := newTestContainer(t).GetFeedRanges(t.Context(), nil)
	require.Zero(t, page)
	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientError, cosmosErr.Code)
	require.ErrorContains(t, err, "CGO_ENABLED=1")
	response, err := newTestContainer(t).GetFeedRangeForPartitionKey(t.Context(), NewPartitionKeyString("synthetic"), nil)
	require.Zero(t, response)
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientError, cosmosErr.Code)
	require.ErrorContains(t, err, "CGO_ENABLED=1")
}
