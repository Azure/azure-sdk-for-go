// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos_test

import (
	"context"
	"encoding/json"
	"errors"
	"log"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2"
)

func ExampleIfMatch() {
	container, closeClient := exampleContainer()
	// Use the ETag from a prior item response.
	condition, err := azcosmos.IfMatch(azcore.ETag(`"previous-etag"`))
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	_, err = container.ReplaceItem(context.TODO(), azcosmos.NewPartitionKeyString("partition"), "item",
		json.RawMessage(`{"id":"item","pk":"partition","quantity":2}`),
		&azcosmos.ReplaceItemOptions{Precondition: condition})
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	closeClient()
}

// A write that must not overwrite someone else's change reads the item, changes it, and writes it
// back only while its ETag is unchanged. When another writer got in first the replace fails with
// CodePreconditionFailed, so read the fresh copy and apply the change again.
func ExampleIfMatch_optimisticConcurrency() {
	container, closeClient := exampleContainer()
	pk := azcosmos.NewPartitionKeyString("gear-surf-surfboards")

	const maxAttempts = 5
	for attempt := 1; ; attempt++ {
		response, err := container.ReadItem(context.TODO(), pk, "item-1", nil)
		if err != nil {
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", err)
		}
		item, err := response.IntoModel[catalogItem]()
		if err != nil {
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", err)
		}
		item.Quantity--

		condition, err := azcosmos.IfMatch(response.ETag)
		if err != nil {
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", err)
		}
		_, err = container.ReplaceItem(context.TODO(), pk, item.ID, item,
			&azcosmos.ReplaceItemOptions{Precondition: condition})

		var cosmosErr *azcosmos.Error
		if errors.As(err, &cosmosErr) && cosmosErr.Code == azcosmos.CodePreconditionFailed && attempt < maxAttempts {
			continue
		}
		if err != nil {
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", err)
		}
		break
	}
	closeClient()
}

func ExampleIfNoneMatch() {
	container, closeClient := exampleContainer()
	condition, err := azcosmos.IfNoneMatch(azcore.ETag(`"cached-etag"`))
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	response, err := container.ReadItem(context.TODO(), azcosmos.NewPartitionKeyString("partition"), "item",
		&azcosmos.ReadItemOptions{Precondition: condition})
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	log.Printf("conditional read returned %d bytes", len(response.Value))
	closeClient()
}
