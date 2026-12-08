// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

package e2e

import (
	"fmt"
	"net/http"
	"testing"
	"time"

	azcosmos "github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2"
	"github.com/stretchr/testify/require"
)

type changeFeedDocument struct {
	ID string `json:"id"`
}

func TestChangeFeedPaginationResumesWithoutLossOrDuplication(t *testing.T) {
	const scenarioID = "changefeed.pagination-resume"
	fx := newFixture(t, scenarioID, "")
	run := uniqueID(t)
	partitionKey := run + "-partition"
	pk := azcosmos.NewPartitionKeyString(partitionKey)
	const itemCount = 6
	wanted := make(map[string]bool, itemCount)
	for i := range itemCount {
		id := fmt.Sprintf("%s-item-%d", run, i)
		_, err := fx.Container.CreateItem(t.Context(), pk, id, mustMarshalItem(t, item(id, partitionKey, int64(i))), nil)
		require.NoError(t, err)
		trackItem(t, fx.Container, pk, id)
		wanted[id] = false
	}

	scope := azcosmos.NewFeedScopeForPartitionKey(pk)
	start := azcosmos.NewChangeFeedStartFromBeginning()
	first := fx.Container.NewChangeFeedPager[changeFeedDocument](scope, start, &azcosmos.ChangeFeedOptions{
		Mode: azcosmos.ChangeFeedModeLatestVersion,
		Feed: azcosmos.FeedOptions{PageSizeHint: 1},
	})
	t.Cleanup(func() { require.NoError(t, first.Close()) })

	var firstPage azcosmos.ChangeFeedResponse[changeFeedDocument]
	for range 8 {
		var err error
		firstPage, err = first.NextPage(t.Context())
		require.NoError(t, err)
		if len(firstPage.Items) > 0 {
			break
		}
	}
	require.NotEmpty(t, firstPage.Items, "the initial snapshot must contain the seeded items")
	require.Less(t, len(firstPage.Items), itemCount, "the checkpoint must interrupt a multi-page snapshot")
	accept := func(items []azcosmos.ChangeFeedItem[changeFeedDocument]) {
		for _, change := range items {
			require.NotNil(t, change.Current, "latest-version changes must carry the current image")
			id := change.Current.ID
			seen, expected := wanted[id]
			require.Truef(t, expected, "unexpected change-feed item %q", id)
			require.Falsef(t, seen, "change-feed item %q was replayed", id)
			wanted[id] = true
		}
	}
	accept(firstPage.Items)
	token, err := first.ContinuationToken(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, token)
	require.NoError(t, first.Close())

	resumeFixture := newFixture(t, scenarioID, "")
	resumed := resumeFixture.Container.NewChangeFeedPager[changeFeedDocument](scope, start, &azcosmos.ChangeFeedOptions{
		Mode: azcosmos.ChangeFeedModeLatestVersion,
		Feed: azcosmos.FeedOptions{PageSizeHint: 1, ContinuationToken: token},
	})
	t.Cleanup(func() { require.NoError(t, resumed.Close()) })

	allSeen := func() bool {
		for _, seen := range wanted {
			if !seen {
				return false
			}
		}
		return true
	}
	for range itemCount + 8 {
		if allSeen() {
			break
		}
		page, err := resumed.NextPage(t.Context())
		require.NoError(t, err)
		accept(page.Items)
	}
	require.True(t, allSeen(), "resume must deliver every remaining item from the stable snapshot")
	page, err := resumed.NextPage(t.Context())
	require.NoError(t, err)
	require.Empty(t, page.Items, "the completed snapshot must not replay changes after resume")
}

// The pinned emulator gates AllVersionsAndDeletes starts on every container, so this scenario uses
// the profile's shared container rather than one created with a change-feed retention policy.
func TestChangeFeedAllVersionsStartValidation(t *testing.T) {
	fx := newFixture(t, "changefeed.all-versions-start-validation", "")
	scope := azcosmos.NewFeedScopeForPartitionKey(azcosmos.NewPartitionKeyString(uniqueID(t)))
	options := &azcosmos.ChangeFeedOptions{Mode: azcosmos.ChangeFeedModeAllVersionsAndDeletes}

	supported := fx.Container.NewChangeFeedPager[changeFeedDocument](scope, azcosmos.NewChangeFeedStartFromNow(), options)
	page, err := supported.NextPage(t.Context())
	require.NoError(t, err, "StartFromNow is the supported all-versions positive control")
	require.Contains(t, []int{http.StatusOK, http.StatusNotModified}, page.StatusCode)
	require.True(t, supported.More())
	require.NoError(t, supported.Close())

	for _, tt := range []struct {
		name  string
		start azcosmos.ChangeFeedStartFrom
	}{
		{name: "beginning", start: azcosmos.NewChangeFeedStartFromBeginning()},
		{name: "point-in-time", start: azcosmos.NewChangeFeedStartFromPointInTime(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC))},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pager := fx.Container.NewChangeFeedPager[changeFeedDocument](scope, tt.start, options)
			page, err := pager.NextPage(t.Context())
			require.Zero(t, page)
			cosmosErr := requireCode(t, err, azcosmos.CodeBadRequest)
			require.Equal(t, http.StatusBadRequest, cosmosErr.StatusCode)
			require.True(t, cosmosErr.FromWire, "the emulator must reject the unsupported start")
			require.False(t, pager.More())
			require.NoError(t, pager.Close())
		})
	}
}
