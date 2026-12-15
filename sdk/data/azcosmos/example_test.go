// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

// cSpell:ignore Contoso upserted

package azcosmos_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/v2"
)

type catalogItem struct {
	ID           string `json:"id"`
	CategoryName string `json:"categoryName"`
	Quantity     int    `json:"quantity"`
}

func ExampleContainerClient_NewQueryItemsPager() {
	container, closeClient := exampleContainer()
	query, err := azcosmos.NewQuery("SELECT * FROM c WHERE c.price >= @minimum").
		WithParameter("@minimum", 10)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	scope := azcosmos.NewFeedScopeForPartitionKey(azcosmos.NewPartitionKeyString("catalog"))
	pager := container.NewQueryItemsPager[catalogItem](query, scope, &azcosmos.QueryOptions{
		Feed: azcosmos.FeedOptions{PageSizeHint: 25},
	})
	for pager.More() {
		page, err := pager.NextPage(context.TODO())
		if err != nil {
			closeErr := pager.Close()
			closeClient()
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", errors.Join(err, closeErr))
		}
		log.Printf("received %d items, charge %.2f RU", len(page.Items), page.RequestCharge)
		// To pause, call pager.ContinuationToken(ctx) before exhaustion, then Close.
	}
	if err := pager.Close(); err != nil {
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	closeClient()
}

// A discovered feed range scopes a query to one slice of the container's effective partition keys.
func ExampleFeedRange_scopedQuery() {
	container, closeClient := exampleContainer()
	discovered, err := container.GetFeedRanges(context.TODO(), nil)
	if err != nil || len(discovered.FeedRanges) == 0 {
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %v (%d feed ranges)", err, len(discovered.FeedRanges))
	}
	feedRange := discovered.FeedRanges[0]
	pager := container.NewQueryItemsPager[json.RawMessage](azcosmos.NewQuery("SELECT * FROM c"),
		azcosmos.NewFeedScopeForFeedRange(feedRange), nil)
	for pager.More() {
		page, err := pager.NextPage(context.TODO())
		if err != nil {
			closeErr := pager.Close()
			closeClient()
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", errors.Join(err, closeErr))
		}
		log.Printf("received %d items for one EPK range", len(page.Items))
	}
	if err := pager.Close(); err != nil {
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	closeClient()
}

// Each discovered range gets its own pager and its own checkpoint. A token is valid only for the
// container, scope, mode and start it came from, so key the stored token by the range.
func ExampleContainerClient_NewChangeFeedPager_feedRanges() {
	container, closeClient := exampleContainer()
	ctx := context.TODO()
	discovered, err := container.GetFeedRanges(ctx, nil)
	if err != nil {
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	type checkpoint struct {
		feedRange azcosmos.FeedRange
		token     string
		err       error
	}
	completed := make(chan checkpoint, len(discovered.FeedRanges))
	var workers sync.WaitGroup
	for _, feedRange := range discovered.FeedRanges {
		workers.Go(func() {
			token, err := func() (token string, err error) {
				scope := azcosmos.NewFeedScopeForFeedRange(feedRange)
				pager := container.NewChangeFeedPager(scope, azcosmos.NewChangeFeedStartFromBeginning(), nil)
				defer func() { err = errors.Join(err, pager.Close()) }()
				page, err := pager.NextPage(ctx)
				if err != nil {
					return "", err
				}
				log.Printf("process %d envelopes for one range", len(page.Items))
				return pager.ContinuationToken(ctx)
			}()
			completed <- checkpoint{feedRange: feedRange, token: token, err: err}
		})
	}
	workers.Wait()
	close(completed)
	checkpoints := make(map[string]string)
	for result := range completed {
		if result.err != nil {
			closeClient()
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", result.err)
		}
		// Replace this in-memory store with durable application storage.
		checkpoints[result.feedRange.String()] = result.token
	}
	closeClient()
}

func ExampleContainerClient_NewChangeFeedPager() {
	container, closeClient := exampleContainer()
	scope := azcosmos.NewFeedScopeForPartitionKey(azcosmos.NewPartitionKeyString("catalog"))
	pager := container.NewChangeFeedPager(scope, azcosmos.NewChangeFeedStartFromNow(), nil)
	for poll := 0; poll < 3 && pager.More(); poll++ {
		page, err := pager.NextPage(context.TODO())
		if err != nil {
			closeErr := pager.Close()
			closeClient()
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", errors.Join(err, closeErr))
		}
		log.Printf("received %d change feed items, charge %.2f RU", len(page.Items), page.RequestCharge)
		if page.StatusCode == http.StatusNotModified {
			// An idle page is not EOF; the application chooses its polling cadence.
			time.Sleep(time.Second)
		}
	}
	if err := pager.Close(); err != nil {
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	closeClient()
}

func ExampleContainerClient_NewReadManyItemsPager() {
	container, closeClient := exampleContainer()
	catalog := azcosmos.NewPartitionKeyString("catalog")
	// Missing items are omitted, and items can arrive in any order.
	selection := azcosmos.NewReadManyItemsSelection(
		azcosmos.NewItemIdentity(catalog, "item1"),
		azcosmos.NewItemIdentity(catalog, "item2"),
	)
	pager := container.NewReadManyItemsPager[catalogItem](selection, nil)
	for pager.More() {
		page, err := pager.NextPage(context.TODO())
		if err != nil {
			closeErr := pager.Close()
			closeClient()
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", errors.Join(err, closeErr))
		}
		for _, item := range page.Items {
			log.Printf("read %s (quantity %d)", item.ID, item.Quantity)
		}
	}
	if err := pager.Close(); err != nil {
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	closeClient()
}

func ExampleDecodeChangeFeedItem() {
	raw := []byte(`{"current":{"id":"item1","quantity":2},"metadata":{"operationType":"create"}}`)
	change, err := azcosmos.DecodeChangeFeedItem[catalogItem](raw)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	if change.Current != nil {
		log.Printf("changed item %s", change.Current.ID)
	}
}

func ExampleChangeFeedPager_ContinuationToken() {
	container, closeClient := exampleContainer()
	scope := azcosmos.NewFeedScopeForFullContainer()
	mode := azcosmos.ChangeFeedModeLatestVersion
	start := azcosmos.NewChangeFeedStartFromBeginning()
	pager := container.NewChangeFeedPager(scope, start,
		&azcosmos.ChangeFeedOptions{Mode: mode})
	page, err := pager.NextPage(context.TODO())
	if err != nil {
		closeErr := pager.Close()
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", errors.Join(err, closeErr))
	}
	log.Printf("process %d raw change envelopes before saving progress", len(page.Items))
	token, err := pager.ContinuationToken(context.TODO())
	if err != nil {
		closeErr := pager.Close()
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", errors.Join(err, closeErr))
	}
	if err := pager.Close(); err != nil {
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	// Persist the token and original start after processing. A token is not an acknowledgement.
	resumed := container.NewChangeFeedPager(scope, start,
		&azcosmos.ChangeFeedOptions{Mode: mode, Feed: azcosmos.FeedOptions{ContinuationToken: token}})
	page, err = resumed.NextPage(context.TODO())
	if err != nil {
		closeErr := resumed.Close()
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", errors.Join(err, closeErr))
	}
	log.Printf("resumed with %d raw change envelopes", len(page.Items))
	if err := resumed.Close(); err != nil {
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	closeClient()
}

// exampleContainer builds the client and container the operation examples below work against, so
// that each of those can show the operation rather than repeating the setup. ExampleNewClient
// shows the construction it stands in for.
//
// The returned function closes the client. It is called rather than deferred because a deferred
// call would not run if a later log.Fatalf fired.
func exampleContainer() (*azcosmos.ContainerClient, func()) {
	cred, err := azidentity.NewDefaultAzureCredential(nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	client, err := azcosmos.NewClient(context.TODO(), "https://myaccount.documents.azure.com", cred, nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	container, err := client.NewContainer(context.TODO(), "myDatabase", "myContainer")
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	return container, func() {
		if err := client.Close(); err != nil {
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", err)
		}
	}
}

// A client is safe for concurrent use and holds the caches that make requests cheap, so create one
// per account and keep it for the lifetime of the application rather than one per operation.
//
// Close is called directly rather than deferred here only because log.Fatalf would skip a deferred
// call. In an application that returns errors rather than exiting, defer it.
func ExampleNewClient() {
	cred, err := azidentity.NewDefaultAzureCredential(nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	client, err := azcosmos.NewClient(context.TODO(), "https://myaccount.documents.azure.com", cred, nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	container, err := client.NewContainer(context.TODO(), "myDatabase", "myContainer")
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	log.Printf("ready to operate on container %s", container.ID())

	if err := client.Close(); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
}

// An account key authenticates too, though Entra ID is preferable where it is available.
//
// Routing is worth setting when the preferred region order is known.
func ExampleNewClientWithKey() {
	cred, err := azcosmos.NewKeyCredential("bXktYWNjb3VudC1rZXk=")
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	client, err := azcosmos.NewClientWithKey(context.TODO(), "https://myaccount.documents.azure.com", cred, &azcosmos.ClientOptions{
		Routing: azcosmos.PreferredRegions(azcosmos.RegionEastUS),
	})

	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	if err := client.Close(); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
}

func ExampleClient_CreateDatabase() {
	cred, err := azcosmos.NewKeyCredential("bXktYWNjb3VudC1rZXk=")
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	client, err := azcosmos.NewClientWithKey(context.TODO(), "https://myaccount.documents.azure.com", cred, nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	databaseResponse, err := client.CreateDatabase(context.TODO(), azcosmos.DatabaseProperties{
		ID: "catalog",
	}, &azcosmos.CreateDatabaseOptions{
		Throughput: &azcosmos.ThroughputProperties{ManualThroughput: to.Ptr(uint64(400))},
	})
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	database, err := client.NewDatabase(databaseResponse.DatabaseProperties.ID)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	containerResponse, err := database.CreateContainer(context.TODO(), azcosmos.ContainerProperties{
		ID: "products",
		PartitionKeyDefinition: azcosmos.PartitionKeyDefinition{
			Paths: []string{"/category"},
		},
	}, nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	container, err := database.NewContainer(context.TODO(), containerResponse.ContainerProperties.ID)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	read, err := container.Read(context.TODO(), nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	read.ContainerProperties.DefaultTimeToLive = to.Ptr(int32(3600))
	if _, err := container.Replace(context.TODO(), read.ContainerProperties, &azcosmos.ReplaceContainerOptions{
		IfMatchETag: read.ContainerProperties.ETag,
	}); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	pager := database.NewQueryContainersPager(azcosmos.NewQuery("SELECT * FROM c"), nil)
	for pager.More() {
		page, err := pager.NextPage(context.TODO())
		if err != nil {
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", err)
		}
		log.Printf("discovered %d containers", len(page.Items))
	}
	if err := pager.Close(); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	poller, err := database.BeginReplaceThroughput(context.TODO(), azcosmos.ThroughputProperties{
		ManualThroughput: to.Ptr(uint64(600)),
	}, nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	changed, err := poller.PollUntilDone(context.TODO(), nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	log.Printf("updated shared throughput to %d RU/s", *changed.ThroughputProperties.ManualThroughput)
	if _, err := container.Delete(context.TODO(), nil); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	if _, err := database.Delete(context.TODO(), nil); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	if err := client.Close(); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
}

// When the regions to prefer are known ahead of time, give them explicitly. The order is a
// preference, not a restriction: once it is exhausted the client may still use other regions.
func ExamplePreferredRegions() {
	options := &azcosmos.ClientOptions{
		Routing: azcosmos.PreferredRegions(azcosmos.RegionEastUS, azcosmos.RegionWestUS),
	}

	log.Printf("client will prefer East US, then West US: %+v", options.Routing)
}

func ExampleContainerClient_CreateItem() {
	container, closeClient := exampleContainer()

	item := catalogItem{ID: "item-1", CategoryName: "gear-surf-surfboards"}

	// The partition key value must match the value of the partition key path in the item, and the
	// id must match the item's own id property.
	pk := azcosmos.NewPartitionKeyString("gear-surf-surfboards")

	response, err := container.CreateItem(context.TODO(), pk, "item-1", item, nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	log.Printf("created the item, charged %v RU", response.RequestCharge)

	closeClient()
}

func ExampleContainerClient_ReadItem() {
	container, closeClient := exampleContainer()
	pk := azcosmos.NewPartitionKeyString("gear-surf-surfboards")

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
	log.Printf("read item %v, charged %v RU", item.ID, response.RequestCharge)

	closeClient()
}

func ExampleNewRuntime() {
	runtime, err := azcosmos.NewRuntime(&azcosmos.RuntimeOptions{
		ApplicationID: "order-service",
		Operation:     azcosmos.OperationOptions{EndToEndTimeout: to.Ptr(10 * time.Second)},
	})
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	credential, err := azidentity.NewDefaultAzureCredential(nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	client, err := azcosmos.NewClient(context.TODO(), "https://myaccount.documents.azure.com", credential, &azcosmos.ClientOptions{
		Runtime:   runtime,
		Operation: azcosmos.OperationOptions{BinaryEncoding: &azcosmos.BinaryEncodingOptions{}},
	})
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	container, err := client.NewContainer(context.TODO(), "database", "container")
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	_, err = container.ReadItem(context.TODO(), azcosmos.NewPartitionKeyString("partition"), "item", &azcosmos.ReadItemOptions{
		Operation: azcosmos.OperationOptions{EndToEndTimeout: to.Ptr(2 * time.Second)},
	})
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	if err := client.Close(); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	if err := runtime.Close(); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
}

func ExampleContainerClient_ReplaceItem() {
	container, closeClient := exampleContainer()
	pk := azcosmos.NewPartitionKeyString("gear-surf-surfboards")

	item := catalogItem{ID: "item-1", CategoryName: "gear-surf-surfboards", Quantity: 3}

	response, err := container.ReplaceItem(context.TODO(), pk, "item-1", item, nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	log.Printf("replaced the item, charged %v RU", response.RequestCharge)

	closeClient()
}

func ExampleContainerClient_UpsertItem() {
	container, closeClient := exampleContainer()
	pk := azcosmos.NewPartitionKeyString("gear-surf-surfboards")

	item := catalogItem{ID: "item-1", CategoryName: "gear-surf-surfboards", Quantity: 3}

	response, err := container.UpsertItem(context.TODO(), pk, "item-1", item, nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	log.Printf("upserted the item, charged %v RU", response.RequestCharge)

	closeClient()
}

func ExampleContainerClient_DeleteItem() {
	container, closeClient := exampleContainer()
	pk := azcosmos.NewPartitionKeyString("gear-surf-surfboards")

	response, err := container.DeleteItem(context.TODO(), pk, "item-1", nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	log.Printf("deleted the item, charged %v RU", response.RequestCharge)

	closeClient()
}

func ExampleContainerClient_PatchItem() {
	container, closeClient := exampleContainer()
	pk := azcosmos.NewPartitionKeyString("gear-surf-surfboards")

	var operations azcosmos.PatchOperations
	if err := operations.SetCondition("from c where c.quantity < 5"); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	if err := operations.AppendSet("/quantity", 5); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	if err := operations.AppendIncrement("/inventoryCount", 1); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	response, err := container.PatchItem(context.TODO(), pk, "item-1", operations, &azcosmos.PatchItemOptions{
		Strategy: azcosmos.PatchStrategyServerSide,
	})
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	log.Printf("patched the item, charged %v RU", response.RequestCharge)
	if len(response.Value) != 0 {
		item, err := response.IntoModel[catalogItem]()
		if err != nil {
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", err)
		}
		log.Printf("updated quantity: %d", item.Quantity)
	}

	closeClient()
}

type numberPreservingModel map[string]any

func (m *numberPreservingModel) UnmarshalJSON(data []byte) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode((*map[string]any)(m)); err != nil {
		return err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return errors.New("unexpected trailing JSON value")
		}
		return err
	}
	return nil
}

func ExampleContainerClient_NewQueryItemsPager_modelHook() {
	cred, err := azidentity.NewDefaultAzureCredential(nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	client, err := azcosmos.NewClient(context.TODO(), "https://myaccount.documents.azure.com", cred, nil)
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	container, err := client.NewContainer(context.TODO(), "myDatabase", "myContainer")
	if err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	pager := container.NewQueryItemsPager[numberPreservingModel](
		azcosmos.NewQuery("SELECT c.quantity FROM c"),
		azcosmos.NewFeedScopeForPartitionKey(azcosmos.NewPartitionKeyString("catalog")), nil)
	for pager.More() {
		page, err := pager.NextPage(context.TODO())
		if err != nil {
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", err)
		}
		for _, projection := range page.Items {
			log.Printf("quantity without float64 rounding: %v", projection["quantity"])
		}
	}
	if err := pager.Close(); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	if err := client.Close(); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
}

func ExampleContainerClient_NewQueryItemsPager_scalar() {
	container, closeClient := exampleContainer()
	pager := container.NewQueryItemsPager[*int](
		azcosmos.NewQuery("SELECT VALUE c.quantity FROM c"),
		azcosmos.NewFeedScopeForPartitionKey(azcosmos.NewPartitionKeyString("catalog")), nil)
	for pager.More() {
		page, err := pager.NextPage(context.TODO())
		if err != nil {
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", err)
		}
		for _, quantity := range page.Items {
			if quantity != nil {
				log.Printf("quantity: %d", *quantity)
			}
		}
	}
	if err := pager.Close(); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	closeClient()
}

// Reads can relax the account's consistency level, and can carry a session token captured from a
// write elsewhere so that the read is guaranteed to observe it.
func ExampleContainerClient_ReadItem_sessionConsistency() {
	container, closeClient := exampleContainer()

	options := &azcosmos.ReadItemOptions{
		Operation: azcosmos.OperationOptions{
			ConsistencyStrategy: azcosmos.ReadConsistencyStrategySession,
		},
		// Taken from the ItemResponse of the write this read needs to observe.
		SessionToken: "0:-1#42",
	}

	pk := azcosmos.NewPartitionKeyString("gear-surf-surfboards")

	if _, err := container.ReadItem(context.TODO(), pk, "item-1", options); err != nil {
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	closeClient()
}

// A missing item is reported as an *azcosmos.Error with the CodeNotFound code, which is usually
// something to handle rather than to fail on.
func ExampleError() {
	container, closeClient := exampleContainer()
	pk := azcosmos.NewPartitionKeyString("gear-surf-surfboards")

	_, err := container.ReadItem(context.TODO(), pk, "item-1", nil)

	var cosmosErr *azcosmos.Error
	switch {
	case err == nil:
		log.Println("read the item")
	case errors.As(err, &cosmosErr) && cosmosErr.Code == azcosmos.CodeNotFound:
		log.Println("no such item")
	default:
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}

	closeClient()
}

// A container with a hierarchical partition key takes one component per level of its definition,
// in the order the paths are declared.
func ExamplePartitionKey_hierarchical() {
	pk := azcosmos.NewPartitionKeyString("Contoso").
		AppendString("Redmond").
		AppendNumber(98052)

	log.Printf("built a partition key with %d components", pk.Len())
}

// Feed-range discovery requires a supported cgo build that can reach the native driver.
func ExampleContainerClient_GetFeedRanges() {
	container, closeClient := exampleContainer()
	discovered, err := container.GetFeedRanges(context.TODO(), nil)
	if err != nil {
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	catalog, err := container.GetFeedRangeForPartitionKey(context.TODO(), azcosmos.NewPartitionKeyString("catalog"), nil)
	if err != nil {
		closeClient()
		// TODO: Update the following line with your application specific error handling logic
		log.Fatalf("ERROR: %s", err)
	}
	// Feed ranges own no native resources, so they remain usable after the client closes.
	closeClient()
	for _, feedRange := range discovered.FeedRanges {
		// Persist the string form with the container identity; ParseFeedRange restores it later.
		restored, err := azcosmos.ParseFeedRange(feedRange.String())
		if err != nil {
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", err)
		}
		contains, err := catalog.FeedRange.IsSubsetOf(restored)
		if err != nil {
			// TODO: Update the following line with your application specific error handling logic
			log.Fatalf("ERROR: %s", err)
		}
		log.Printf("range %q contains the catalog key: %t", restored.String(), contains)
	}
}
