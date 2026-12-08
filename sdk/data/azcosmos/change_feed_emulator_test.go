// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

// cSpell:ignore AVAD

package azcosmos

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// These tests cover binding and scope isolation, not historical/AVAD emulator fidelity.
func TestEmulatorChangeFeedPartitionIsolation(t *testing.T) {
	for _, hierarchical := range []bool{false, true} {
		t.Run(fmt.Sprintf("hierarchical-%t", hierarchical), func(t *testing.T) {
			client, databaseID, containerID := emulatorClient(t)
			if hierarchical {
				containerID = "query-hierarchical"
			}
			container, err := client.NewContainer(t.Context(), databaseID, containerID)
			require.NoError(t, err)
			prefix := fmt.Sprintf("change-feed-%d", time.Now().UnixNano())
			key := NewPartitionKeyString(prefix)
			foreignKey := NewPartitionKeyString(prefix + "-other")
			if hierarchical {
				key = key.AppendString("child")
				foreignKey = NewPartitionKeyString(prefix).AppendString("other-child")
			}
			wanted := map[string]bool{prefix + "-first": false, prefix + "-second": false}
			foreignID := prefix + "-foreign"
			for id := range wanted {
				seedChangeFeedEmulatorItem(t, container, key, id, prefix, "child")
			}
			foreignPartition, foreignChild := prefix+"-other", "child"
			if hierarchical {
				foreignPartition, foreignChild = prefix, "other-child"
			}
			seedChangeFeedEmulatorItem(t, container, foreignKey, foreignID, foreignPartition, foreignChild)
			pager := container.NewChangeFeedPager[changeFeedEmulatorDocument](NewFeedScopeForPartitionKey(key), NewChangeFeedStartFromBeginning(),
				&ChangeFeedOptions{Feed: FeedOptions{PageSizeHint: 100}, Operation: OperationOptions{EndToEndTimeout: to(5 * time.Second)}})
			defer func() { require.NoError(t, pager.Close()) }()
			for range 8 {
				page, err := pager.NextPage(t.Context())
				require.NoError(t, err)
				for _, item := range page.Items {
					id := changeFeedEmulatorChangeID(t, item)
					require.NotEqual(t, foreignID, id, "a different complete partition key must remain isolated")
					_, expected := wanted[id]
					require.True(t, expected, "unexpected item %q from another partition", id)
					wanted[id] = true
				}
				require.True(t, pager.More(), "scope polling must not permanently exhaust")
			}
			for id, seen := range wanted {
				require.True(t, seen, "the target partition must include %q", id)
			}
		})
	}
}

func TestEmulatorChangeFeedFullContainerScope(t *testing.T) {
	container := emulatorContainer(t)
	prefix := fmt.Sprintf("change-feed-container-%d", time.Now().UnixNano())
	wanted := map[string]bool{prefix + "-first": false, prefix + "-second": false}
	for id := range wanted {
		seedChangeFeedEmulatorItem(t, container, NewPartitionKeyString(id), id, id, "child")
	}
	pager := container.NewChangeFeedPager[changeFeedEmulatorDocument](NewFeedScopeForFullContainer(), NewChangeFeedStartFromBeginning(),
		&ChangeFeedOptions{Feed: FeedOptions{PageSizeHint: 1000}, Operation: OperationOptions{EndToEndTimeout: to(5 * time.Second)}})
	defer func() { require.NoError(t, pager.Close()) }()
	for range 32 {
		page, err := pager.NextPage(t.Context())
		require.NoError(t, err)
		for _, item := range page.Items {
			id := changeFeedEmulatorChangeID(t, item)
			if _, expected := wanted[id]; expected {
				wanted[id] = true
			}
		}
		require.True(t, pager.More())
		if wanted[prefix+"-first"] && wanted[prefix+"-second"] {
			break
		}
	}
	for id, seen := range wanted {
		require.True(t, seen, "full-container polling must include %q", id)
	}
}

func seedChangeFeedEmulatorItem(t *testing.T, container *ContainerClient, key PartitionKey, id, partition, child string) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"id": id, "pk": partition, "child": child})
	require.NoError(t, err)
	_, err = container.CreateItem(t.Context(), key, id, json.RawMessage(body), nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_, err := container.DeleteItem(ctx, key, id, nil)
		require.NoError(t, err)
	})
}

type changeFeedEmulatorDocument struct {
	ID string `json:"id"`
}

// changeFeedEmulatorChangeID reads the ID from a typed change. The pinned snapshot-only emulator
// returns plain documents rather than v2 envelopes; the pager decodes those into Current.
func changeFeedEmulatorChangeID(t *testing.T, item ChangeFeedItem[changeFeedEmulatorDocument]) string {
	t.Helper()
	require.NotNil(t, item.Current, "every emulator change must carry a current image")
	return item.Current.ID
}
