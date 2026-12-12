// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build !cgo || !((darwin && !ios && arm64) || (linux && !android && (amd64 || arm64)))

package azcosmos

import "context"

func (c *ContainerClient) getFeedRanges(context.Context, bool) (GetFeedRangesResponse, error) {
	return GetFeedRangesResponse{}, newDriverUnavailableError()
}

func (c *ContainerClient) getFeedRangeForPartitionKey(context.Context, PartitionKey) (FeedRangeResponse, error) {
	return FeedRangeResponse{}, newDriverUnavailableError()
}
