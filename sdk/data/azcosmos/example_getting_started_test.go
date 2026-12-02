// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

// cSpell:ignore contoso upserted upserts

package azcosmos_test

import (
	"context"
	"log"
	"os"

	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2"
)

// order is the item stored by this example. The container is partitioned on /customer.
type order struct {
	ID       string `json:"id"`
	Customer string `json:"customer"`
	Status   string `json:"status"`
	Quantity int    `json:"quantity"`
}

func requireEnv(name string) string {
	value := os.Getenv(name)
	if value == "" {
		log.Fatalf("set %s before running this example", name)
	}
	return value
}

// This example signs in with Microsoft Entra ID, then upserts, reads, replaces, queries and deletes
// one item in an existing container. The identity needs the Cosmos DB data-plane role
// "Cosmos DB Built-in Data Contributor"; see the README for the setup commands.
//
// Set AZURE_COSMOS_ENDPOINT, AZURE_COSMOS_DATABASE and AZURE_COSMOS_CONTAINER first. The container
// must use /customer as its partition key path.
func Example() {
	ctx := context.TODO()

	cred, err := azidentity.NewDefaultAzureCredential(nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	// A client is safe for concurrent use. Create one per account and reuse it.
	client, err := azcosmos.NewClient(ctx, requireEnv("AZURE_COSMOS_ENDPOINT"), cred, nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	container, err := client.NewContainer(ctx, requireEnv("AZURE_COSMOS_DATABASE"), requireEnv("AZURE_COSMOS_CONTAINER"))
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	// Every item operation takes the item's partition key value.
	pk := azcosmos.NewPartitionKeyString("contoso")

	// Upsert rather than create, so the example can be run again after an interrupted run.
	item := order{ID: "order-1", Customer: "contoso", Status: "new", Quantity: 2}
	upserted, err := container.UpsertItem(ctx, pk, item.ID, item, nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	log.Printf("upserted %s, status %d, charged %.2f RU", item.ID, upserted.StatusCode, upserted.RequestCharge)

	read, err := container.ReadItem(ctx, pk, item.ID, nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	stored, err := read.IntoModel[order]()
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	log.Printf("read %s with status %q, charged %.2f RU", stored.ID, stored.Status, read.RequestCharge)

	// Replace only if the item is unchanged since it was read.
	stored.Status = "shipped"
	unchanged, err := azcosmos.IfMatch(read.ETag)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	if _, err := container.ReplaceItem(ctx, pk, stored.ID, stored, &azcosmos.ReplaceItemOptions{Precondition: unchanged}); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	query, err := azcosmos.NewQuery("SELECT * FROM c WHERE c.customer = @customer AND c.status = @status").
		WithParameter("@customer", "contoso")
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	if query, err = query.WithParameter("@status", "shipped"); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	pager := container.NewQueryItemsPager[order](query, azcosmos.NewFeedScopeForPartitionKey(pk), nil)
	for pager.More() {
		page, err := pager.NextPage(ctx)
		if err != nil {
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", err)
		}
		for _, match := range page.Items {
			log.Printf("query matched %s with status %q", match.ID, match.Status)
		}
	}
	// Close the pager and the client when finished with them.
	if err := pager.Close(); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	if _, err := container.DeleteItem(ctx, pk, item.ID, nil); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	if err := client.Close(); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
}
