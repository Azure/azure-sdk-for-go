// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"context"
	"encoding/json"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

type diagnosticsRecorder struct {
	mu     sync.Mutex
	events []OperationDiagnostic
}

func (r *diagnosticsRecorder) handle(_ context.Context, diagnostic OperationDiagnostic) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, diagnostic)
}

func (r *diagnosticsRecorder) take() []OperationDiagnostic {
	r.mu.Lock()
	defer r.mu.Unlock()
	events := r.events
	r.events = nil
	return events
}

func newDiagnosticsTestClient(t *testing.T, handler func(context.Context, OperationDiagnostic)) *Client {
	t.Helper()
	client, err := newClient("https://myaccount.documents.azure.com", testAccountKey, nil, &ClientOptions{DiagnosticsHandler: handler})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	return client
}

func TestDiagnosticsHandlerReportsEveryPagerPage(t *testing.T) {
	recorder := &diagnosticsRecorder{}
	client := newDiagnosticsTestClient(t, recorder.handle)
	diagnostics := &Diagnostics{}
	page := queryPage{Response: Response{Diagnostics: diagnostics}, Items: [][]byte{[]byte(`{"id":"a"}`)}}

	query := &QueryItemsPager[json.RawMessage]{client: client, cursor: &testQueryCursor{}, req: queryRequest{databaseID: "db", containerID: "items"}}
	for query.More() {
		_, err := query.NextPage(t.Context())
		require.NoError(t, err)
	}
	_, err := query.NextPage(t.Context())
	require.Error(t, err, "an exhausted pager is a usage error, not an operation")
	events := recorder.take()
	require.Len(t, events, 3)
	for _, event := range events {
		require.Equal(t, OperationDiagnostic{Operation: "QueryItems", DatabaseID: "db", ContainerID: "items"}, event)
	}

	readMany := &ReadManyItemsPager[json.RawMessage]{
		client: client, cursor: &modelQueryCursor{page: page, end: true},
		req: readManyRequest{databaseID: "db", containerID: "items", selection: NewReadManyItemsSelection(NewItemIdentity(NewPartitionKeyString("pk"), "a"))},
	}
	_, err = readMany.NextPage(t.Context())
	require.NoError(t, err)
	require.Equal(t, []OperationDiagnostic{{Operation: "ReadManyItems", DatabaseID: "db", ContainerID: "items", Diagnostics: diagnostics}}, recorder.take())

	changeFeed := &ChangeFeedPager{client: client, cursor: &testChangeFeedCursor{}, req: changeFeedRequest{databaseID: "db", containerID: "items"}}
	_, err = changeFeed.NextPage(t.Context())
	require.NoError(t, err)
	require.Equal(t, []OperationDiagnostic{{Operation: "ReadChangeFeed", DatabaseID: "db", ContainerID: "items"}}, recorder.take())

	databases := &ManagementPager[DatabaseProperties]{
		client: client, cursor: &modelQueryCursor{page: page, end: true},
		request: managementRequest{kind: operationKindQueryDatabases},
	}
	_, err = databases.NextPage(t.Context())
	require.NoError(t, err)
	require.Equal(t, []OperationDiagnostic{{Operation: "QueryDatabases", Diagnostics: diagnostics}}, recorder.take())

	containers := &ManagementPager[ContainerProperties]{
		client: client, cursor: &modelQueryCursor{page: page, end: true},
		request: managementRequest{kind: operationKindQueryContainers, databaseID: "db"},
	}
	_, err = containers.NextPage(t.Context())
	require.NoError(t, err)
	require.Equal(t, []OperationDiagnostic{{Operation: "QueryContainers", DatabaseID: "db", Diagnostics: diagnostics}}, recorder.take())
}

func TestDiagnosticsHandlerUsesErrorDiagnostics(t *testing.T) {
	recorder := &diagnosticsRecorder{}
	client := newDiagnosticsTestClient(t, recorder.handle)
	failure := &Error{Code: CodeThrottled, StatusCode: 429, Diagnostics: &Diagnostics{}}
	pager := &QueryItemsPager[json.RawMessage]{client: client, cursor: &testQueryCursor{nextErr: failure}, req: queryRequest{databaseID: "db", containerID: "items"}}
	_, err := pager.NextPage(t.Context())
	require.ErrorIs(t, err, failure)
	events := recorder.take()
	require.Len(t, events, 1)
	require.Same(t, failure.Diagnostics, events[0].Diagnostics)
	require.ErrorIs(t, events[0].Error, failure)
}

func TestDiagnosticsHandlerReportsAcquiredOneShotCalls(t *testing.T) {
	recorder := &diagnosticsRecorder{}
	client := newDiagnosticsTestClient(t, recorder.handle)
	database := &DatabaseClient{id: "db", client: client}
	container := localTestContainer(client, "db", "items")
	pk := NewPartitionKeyString("pk")
	properties := ContainerProperties{ID: "items", PartitionKeyDefinition: PartitionKeyDefinition{Paths: []string{"/pk"}}}
	throughput := ThroughputProperties{ManualThroughput: to(uint64(400))}
	batch := container.NewTransactionalBatch(pk)
	require.NoError(t, batch.ReadItem("a", nil))

	// A canceled context reaches every call after it acquires the client and before any
	// driver work, so the handler contract is exercised without a native driver.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := []struct {
		operation, databaseID, containerID string
		call                               func() error
	}{
		{"CreateDatabase", "db", "", func() error { _, err := client.CreateDatabase(ctx, DatabaseProperties{ID: "db"}, nil); return err }},
		{"ReadDatabase", "db", "", func() error { _, err := database.Read(ctx, nil); return err }},
		{"DeleteDatabase", "db", "", func() error { _, err := database.Delete(ctx, nil); return err }},
		{"CreateContainer", "db", "items", func() error { _, err := database.CreateContainer(ctx, properties, nil); return err }},
		{"ReadContainer", "db", "items", func() error { _, err := container.Read(ctx, nil); return err }},
		{"ReplaceContainer", "db", "items", func() error { _, err := container.Replace(ctx, properties, nil); return err }},
		{"DeleteContainer", "db", "items", func() error { _, err := container.Delete(ctx, nil); return err }},
		{"ReadThroughput", "db", "items", func() error { _, err := container.ReadThroughput(ctx, nil); return err }},
		{"BeginReplaceThroughput", "db", "", func() error { _, err := database.BeginReplaceThroughput(ctx, throughput, nil); return err }},
		{"ExecuteTransactionalBatch", "db", "items", func() error { _, err := container.ExecuteTransactionalBatch(ctx, batch, nil); return err }},
		{"GetFeedRanges", "db", "items", func() error { _, err := container.GetFeedRanges(ctx, nil); return err }},
		{"GetFeedRangeForPartitionKey", "db", "items", func() error { _, err := container.GetFeedRangeForPartitionKey(ctx, pk, nil); return err }},
	}
	for _, tt := range calls {
		t.Run(tt.operation, func(t *testing.T) {
			err := tt.call()
			require.ErrorIs(t, err, context.Canceled)
			events := recorder.take()
			require.Len(t, events, 1)
			require.Equal(t, tt.operation, events[0].Operation)
			require.Equal(t, tt.databaseID, events[0].DatabaseID)
			require.Equal(t, tt.containerID, events[0].ContainerID)
			require.Nil(t, events[0].Diagnostics)
			require.ErrorIs(t, events[0].Error, context.Canceled)
		})
	}
}

func TestDiagnosticsHandlerSkipsValidationFailures(t *testing.T) {
	recorder := &diagnosticsRecorder{}
	client := newDiagnosticsTestClient(t, recorder.handle)
	container := localTestContainer(client, "db", "items")
	var nilCtx context.Context

	_, err := client.CreateDatabase(t.Context(), DatabaseProperties{}, nil)
	require.Error(t, err)
	_, err = container.ExecuteTransactionalBatch(t.Context(), container.NewTransactionalBatch(NewPartitionKeyString("pk")), nil)
	require.Error(t, err)
	_, err = container.GetFeedRanges(nilCtx, nil)
	require.Error(t, err)
	_, err = container.NewQueryItemsPager[json.RawMessage](Query{}, NewFeedScopeForPartitionKey(NewPartitionKeyString("pk")), nil).NextPage(t.Context())
	require.Error(t, err)
	_, err = client.NewQueryDatabasesPager(NewQuery("SELECT * FROM c"), nil).NextPage(nilCtx)
	require.Error(t, err)
	require.Empty(t, recorder.take())
}

func TestDiagnosticsHandlerCanCloseClientFromPager(t *testing.T) {
	var client *Client
	client = newDiagnosticsTestClient(t, func(context.Context, OperationDiagnostic) {
		require.NoError(t, client.Close())
	})
	pager := &QueryItemsPager[json.RawMessage]{client: client, cursor: &testQueryCursor{}}
	_, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	_, err = client.acquire()
	var closed *Error
	require.ErrorAs(t, err, &closed)
	require.Equal(t, CodeClientClosed, closed.Code)
}
