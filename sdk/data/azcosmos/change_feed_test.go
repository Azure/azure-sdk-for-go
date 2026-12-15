// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestChangeFeedRequestDefaultsAndSnapshots(t *testing.T) {
	scope := NewFeedScopeForPartitionKey(NewPartitionKeyString("partition"))
	start := NewChangeFeedStartFromNow()
	req, err := newChangeFeedRequest(scope, start, nil)
	require.NoError(t, err)
	require.Equal(t, ChangeFeedModeLatestVersion, req.options.Mode)
	require.Equal(t, start, req.startFrom)
	require.Equal(t, scope.partitionKey, req.partitionKey)

	enabled := true
	options := &ChangeFeedOptions{
		Mode: ChangeFeedModeAllVersionsAndDeletes,
		Feed: FeedOptions{PageSizeHint: 5, MaxFanOut: 2, ContinuationToken: "opaque checkpoint"},
		Operation: OperationOptions{
			EnableContentResponseOnWrite: &enabled, ExcludedRegions: []Region{RegionEastUS},
			EndToEndTimeout: to(2500 * time.Millisecond),
			CustomHeaders:   map[string]string{"x-test": "original"},
		},
		SessionToken: "0:1",
	}
	req, err = newChangeFeedRequest(scope, start, options)
	require.NoError(t, err)
	enabled = false
	options.Operation.ExcludedRegions[0] = RegionWestUS
	*options.Operation.EndToEndTimeout = time.Second
	options.Operation.CustomHeaders["x-test"] = "changed"
	options.Mode, options.Feed, options.SessionToken = "", FeedOptions{}, ""
	require.True(t, *req.options.Operation.EnableContentResponseOnWrite)
	require.Equal(t, []Region{RegionEastUS}, req.options.Operation.ExcludedRegions)
	require.Equal(t, 2500*time.Millisecond, *req.options.Operation.EndToEndTimeout)
	require.Equal(t, map[string]string{"x-test": "original"}, req.options.Operation.CustomHeaders)
	require.Equal(t, ChangeFeedModeAllVersionsAndDeletes, req.options.Mode)
	require.Equal(t, FeedOptions{PageSizeHint: 5, MaxFanOut: 2, ContinuationToken: "opaque checkpoint"}, req.options.Feed)
	require.Equal(t, SessionToken("0:1"), req.options.SessionToken)
}

func TestChangeFeedStartAndScopeContracts(t *testing.T) {
	instant := time.Date(2026, 1, 2, 3, 4, 5, 123, time.FixedZone("offset", 3600))
	starts := []ChangeFeedStartFrom{
		NewChangeFeedStartFromBeginning(), NewChangeFeedStartFromNow(),
		NewChangeFeedStartFromPointInTime(instant),
	}
	require.Equal(t, time.UTC, starts[2].time.Location())
	require.True(t, instant.Equal(starts[2].time))
	prefix := NewPartitionKeyString("tenant").AppendNull()
	for _, scope := range []FeedScope{
		NewFeedScopeForPartitionKey(NewPartitionKeyString("partition")),
		NewFeedScopeForPartitionKey(prefix), NewFeedScopeForFullContainer(),
	} {
		for _, mode := range []ChangeFeedMode{ChangeFeedModeLatestVersion, ChangeFeedModeAllVersionsAndDeletes} {
			for _, start := range starts {
				options := &ChangeFeedOptions{Mode: mode, Feed: FeedOptions{ContinuationToken: "not parsed by Go"}}
				req, err := newChangeFeedRequest(scope, start, options)
				require.NoError(t, err, "mode/start service restrictions must not become Go routing policy")
				require.Equal(t, scope.fullContainer, req.fullContainer)
				require.Equal(t, start, req.startFrom)
				require.Equal(t, options.Feed.ContinuationToken, req.options.Feed.ContinuationToken)
			}
		}
	}
}

func TestFeedRangeScopeIsCarriedIntoRequests(t *testing.T) {
	value, err := newFeedRange("40", "80")
	require.NoError(t, err)
	scope := NewFeedScopeForFeedRange(value)

	feed, err := newChangeFeedRequest(scope, NewChangeFeedStartFromBeginning(), nil)
	require.NoError(t, err)
	require.True(t, feed.rangeScope)
	require.Equal(t, value, feed.feedRange)
	require.False(t, feed.fullContainer)

	query, err := newQueryRequest(NewQuery("SELECT * FROM c"), scope, nil)
	require.NoError(t, err)
	require.True(t, query.rangeScope)
	require.Equal(t, value, query.feedRange)
	require.False(t, query.fullContainer)

	for _, other := range []FeedScope{NewFeedScopeForFullContainer(), NewFeedScopeForPartitionKey(NewPartitionKeyString("a"))} {
		feed, err = newChangeFeedRequest(other, NewChangeFeedStartFromBeginning(), nil)
		require.NoError(t, err)
		require.False(t, feed.rangeScope)
		require.Zero(t, feed.feedRange)
	}
}

func TestChangeFeedPagerArgumentAndLifetimeOrdering(t *testing.T) {
	container := newTestContainer(t)
	require.NoError(t, container.database.client.Close())
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	scope, now := NewFeedScopeForFullContainer(), NewChangeFeedStartFromNow()
	for _, tt := range []struct {
		name    string
		scope   FeedScope
		start   ChangeFeedStartFrom
		options *ChangeFeedOptions
		message string
	}{
		{"empty scope", FeedScope{}, now, nil, "partition key"},
		{"zero feed range", NewFeedScopeForFeedRange(FeedRange{}), now, nil, "feed range"},
		{"unset start", scope, ChangeFeedStartFrom{}, nil, "explicit start"},
		{"unset resume start", scope, ChangeFeedStartFrom{}, &ChangeFeedOptions{Feed: FeedOptions{ContinuationToken: "resume"}}, "explicit start"},
		{"invalid start", scope, ChangeFeedStartFrom{kind: 4}, nil, "explicit start"},
		{"negative year", scope, NewChangeFeedStartFromPointInTime(time.Date(-1, 1, 1, 0, 0, 0, 0, time.UTC)), nil, "RFC 3339"},
		{"large year", scope, NewChangeFeedStartFromPointInTime(time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)), nil, "RFC 3339"},
		{"invalid mode", scope, now, &ChangeFeedOptions{Mode: "invalid"}, "mode"},
		{"negative hint", scope, now, &ChangeFeedOptions{Feed: FeedOptions{PageSizeHint: -1}}, "page size hint"},
		{"invalid token", scope, now, &ChangeFeedOptions{Feed: FeedOptions{ContinuationToken: "a\x00b"}}, "continuation token"},
		{"invalid consistency", scope, now, &ChangeFeedOptions{Operation: OperationOptions{ConsistencyStrategy: "invalid"}}, "consistency"},
		{"negative timeout", scope, now, &ChangeFeedOptions{Operation: OperationOptions{EndToEndTimeout: to(-time.Second)}}, "EndToEndTimeout"},
		{"invalid header", scope, now, &ChangeFeedOptions{Operation: OperationOptions{CustomHeaders: map[string]string{"invalid name": "value"}}}, "custom header"},
		{"invalid session", scope, now, &ChangeFeedOptions{SessionToken: "a\x00b"}, "session"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pager := container.NewChangeFeedPager[json.RawMessage](tt.scope, tt.start, tt.options)
			page, err := pager.NextPage(ctx)
			require.Zero(t, page)
			require.ErrorContains(t, err, tt.message)
			require.NotErrorIs(t, err, context.Canceled)
			requireNotDriverUnavailable(t, err)
			token, err := pager.ContinuationToken(ctx)
			require.Empty(t, token)
			require.ErrorContains(t, err, tt.message)
			require.NoError(t, pager.Close())
		})
	}
	page, err := container.NewChangeFeedPager[json.RawMessage](scope, now, nil).NextPage(ctx)
	require.Zero(t, page)
	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientClosed, cosmosErr.Code)
	page, err = newTestContainer(t).NewChangeFeedPager[json.RawMessage](scope, now, nil).NextPage(ctx)
	require.Zero(t, page)
	require.ErrorIs(t, err, context.Canceled)

	pager := newTestContainer(t).NewChangeFeedPager[json.RawMessage](scope, now, nil)
	page, err = pager.NextPage(nil) //nolint:staticcheck // verifies the boundary guard
	require.Zero(t, page)
	require.ErrorContains(t, err, "context must not be nil")
	token, err := pager.ContinuationToken(nil) //nolint:staticcheck // verifies the boundary guard
	require.Empty(t, token)
	require.ErrorContains(t, err, "context must not be nil")
	require.NoError(t, pager.Close())
}

type testChangeFeedCursor struct {
	calls         int
	checkpoints   int
	closed        int
	nextErr       error
	checkpointErr error
	items         [][]byte
	response      Response
	entered       chan struct{}
	proceed       chan struct{}
}

func (c *testChangeFeedCursor) next(context.Context) (changeFeedPage, error) {
	c.calls++
	if c.entered != nil {
		close(c.entered)
		<-c.proceed
	}
	if c.nextErr != nil {
		return changeFeedPage{}, c.nextErr
	}
	if c.calls <= 2 {
		return changeFeedPage{Response: Response{StatusCode: 304}, ETag: "idle-position"}, nil
	}
	if c.items != nil {
		return changeFeedPage{Response: c.response, Items: c.items}, nil
	}
	return changeFeedPage{Items: [][]byte{[]byte(`{"current":{"id":"change"}}`)}}, nil
}

func (c *testChangeFeedCursor) checkpoint(context.Context) (string, error) {
	c.checkpoints++
	if c.checkpointErr != nil {
		return "", c.checkpointErr
	}
	return fmt.Sprintf("checkpoint-%d", c.calls), nil
}

func (c *testChangeFeedCursor) close() { c.closed++ }

func TestChangeFeedPagerIdleAndCheckpointContracts(t *testing.T) {
	cursor := &testChangeFeedCursor{}
	pager := &ChangeFeedPager[json.RawMessage]{client: newTestContainer(t).database.client, cursor: cursor}
	for range 2 {
		page, err := pager.NextPage(t.Context())
		require.NoError(t, err)
		require.Equal(t, 304, page.StatusCode)
		require.EqualValues(t, "idle-position", page.ETag)
		require.Empty(t, page.Items)
		require.True(t, pager.More(), "idle pages must remain pollable")
	}
	for range 2 {
		token, err := pager.ContinuationToken(t.Context())
		require.NoError(t, err)
		require.Equal(t, "checkpoint-2", token)
		require.Equal(t, 2, cursor.calls, "checkpoint must not fetch changes")
	}
	page, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.JSONEq(t, `{"id":"change"}`, string(*page.Items[0].Current))
	require.True(t, pager.More())
	token, err := pager.ContinuationToken(t.Context())
	require.NoError(t, err)
	require.Equal(t, "checkpoint-3", token)
	require.NoError(t, pager.Close())
	require.NoError(t, pager.Close())
	require.False(t, pager.More())
	require.Equal(t, 1, cursor.closed)
	page, err = pager.NextPage(t.Context())
	require.Error(t, err)
	require.Zero(t, page)
	token, err = pager.ContinuationToken(t.Context())
	require.Error(t, err)
	require.Empty(t, token)
	require.Equal(t, 3, cursor.calls)
}

func TestChangeFeedPagerCancellationAndTerminalFailure(t *testing.T) {
	for _, failure := range []error{context.Canceled, context.DeadlineExceeded, &Error{Code: CodeBadRequest, FromWire: true}} {
		for _, checkpoint := range []bool{false, true} {
			cursor := &testChangeFeedCursor{}
			pager := &ChangeFeedPager[json.RawMessage]{client: newTestContainer(t).database.client, cursor: cursor}
			if checkpoint {
				cursor.checkpointErr = failure
				token, err := pager.ContinuationToken(t.Context())
				require.ErrorIs(t, err, failure)
				require.Empty(t, token)
			} else {
				cursor.nextErr = failure
				page, err := pager.NextPage(t.Context())
				require.ErrorIs(t, err, failure)
				require.Zero(t, page)
			}
			require.False(t, pager.More())
			require.Equal(t, 1, cursor.closed)
			require.NoError(t, pager.Close())
			require.Equal(t, 1, cursor.closed)
		}
	}
	cursor := &testChangeFeedCursor{}
	pager := &ChangeFeedPager[json.RawMessage]{client: newTestContainer(t).database.client, cursor: cursor}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	page, err := pager.NextPage(ctx)
	require.Zero(t, page)
	require.ErrorIs(t, err, context.Canceled)
	token, err := pager.ContinuationToken(ctx)
	require.Empty(t, token)
	require.ErrorIs(t, err, context.Canceled)
	require.Zero(t, cursor.calls)
	require.Zero(t, cursor.checkpoints)
	require.True(t, pager.More(), "pre-admission cancellation must not lose progress")
	require.NoError(t, pager.Close())

	unopened := newTestContainer(t).NewChangeFeedPager[json.RawMessage](NewFeedScopeForFullContainer(), NewChangeFeedStartFromNow(), nil)
	token, err = unopened.ContinuationToken(t.Context())
	require.Empty(t, token)
	require.Error(t, err)
	require.True(t, unopened.More())
	require.NoError(t, unopened.Close())
}

func TestChangeFeedCloseWaitsForActiveCall(t *testing.T) {
	client := newTestContainer(t).database.client
	cursor := &testChangeFeedCursor{entered: make(chan struct{}), proceed: make(chan struct{})}
	pager := &ChangeFeedPager[json.RawMessage]{client: client, cursor: cursor}
	next := make(chan error, 1)
	go func() {
		_, err := pager.NextPage(t.Context())
		next <- err
	}()
	<-cursor.entered
	closedPager, closedClient := make(chan error, 1), make(chan error, 1)
	go func() { closedPager <- pager.Close() }()
	go func() { closedClient <- client.Close() }()
	select {
	case err := <-closedPager:
		t.Fatalf("pager closed during an active call: %v", err)
	case err := <-closedClient:
		t.Fatalf("client closed during an active call: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(cursor.proceed)
	require.NoError(t, <-next)
	require.NoError(t, <-closedPager)
	require.NoError(t, <-closedClient)
	require.Equal(t, 1, cursor.closed)
	require.False(t, pager.More())
}

func TestDecodeChangeFeedItem(t *testing.T) {
	type document struct {
		ID string `json:"id"`
		N  int64  `json:"n"`
	}
	const large = int64(9007199254740993)
	for _, tt := range []struct {
		name string
		raw  string
		want ChangeFeedItem[document]
	}{
		{"create", `{"current":{"id":"a"},"metadata":{"operationType":"create"}}`,
			ChangeFeedItem[document]{Current: &document{ID: "a"}, Metadata: &ChangeFeedMetadata{OperationType: "create"}}},
		{"replace", `{"current":{"id":"a","n":9007199254740993},"previous":{"id":"a","n":1},"metadata":{"operationType":"replace","lsn":9007199254740993,"future":true}}`,
			ChangeFeedItem[document]{Current: &document{ID: "a", N: large}, Previous: &document{ID: "a", N: 1}, Metadata: &ChangeFeedMetadata{OperationType: "replace", LSN: to(large)}}},
		{"delete", `{"current":null,"previous":{"id":"a"},"metadata":{"operationType":"delete"}}`,
			ChangeFeedItem[document]{Previous: &document{ID: "a"}, Metadata: &ChangeFeedMetadata{OperationType: "delete"}}},
		{"latest version", `{"current":{"id":"a"},"previous":null,"metadata":null}`,
			ChangeFeedItem[document]{Current: &document{ID: "a"}}},
		{"null envelope images", `{"current":null,"previous":null}`, ChangeFeedItem[document]{}},
		{"metadata-only envelope", `{"metadata":{"operationType":"delete","lsn":4}}`,
			ChangeFeedItem[document]{Metadata: &ChangeFeedMetadata{OperationType: "delete", LSN: to(int64(4))}}},
		{"null metadata-only envelope", `{"metadata":null}`, ChangeFeedItem[document]{}},
		{"full-fidelity delete", `{"current":{},"previous":{ },"metadata":{"operationType":"delete","id":"a","partitionKey":["pk",1]}}`,
			ChangeFeedItem[document]{Metadata: &ChangeFeedMetadata{OperationType: "delete", ID: to("a"), PartitionKey: json.RawMessage(`["pk",1]`)}}},
		{"null delete identity", `{"current":{},"metadata":{"operationType":"delete","id":null,"partitionKey":null}}`,
			ChangeFeedItem[document]{Metadata: &ChangeFeedMetadata{OperationType: "delete"}}},
		{"plain document", `{"id":"plain","n":2,"_ts":1}`, ChangeFeedItem[document]{Current: &document{ID: "plain", N: 2}}},
		{"plain document with reserved properties", `{"id":"plain","current":{"id":"x"},"previous":{"id":"y"},"metadata":{"lsn":1}}`,
			ChangeFeedItem[document]{Current: &document{ID: "plain"}}},
		{"plain document with null reserved properties", `{"id":"plain","current":null,"previous":null,"metadata":null}`,
			ChangeFeedItem[document]{Current: &document{ID: "plain"}}},
		{"reserved names are case-sensitive", `{"Current":{"id":"x"},"n":3}`, ChangeFeedItem[document]{Current: &document{N: 3}}},
		{"empty object", `{}`, ChangeFeedItem[document]{Current: &document{}}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			raw := []byte(tt.raw)
			got, err := decodeChangeFeedItem[document](raw)
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.raw, string(raw))
		})
	}
	for _, raw := range []string{``, `{"current":`, `null`, `[]`, `"plain"`, `{"id":1}`, `{"current":{"id":"a"},"metadata":{"lsn":"bad"}}`} {
		got, err := decodeChangeFeedItem[document]([]byte(raw))
		require.Error(t, err, raw)
		require.Zero(t, got, "do not return a partially decoded item")
	}
	got, err := decodeChangeFeedItem[json.RawMessage]([]byte(`{"current":{"id":"a","x":[1]},"metadata":{"lsn":3}}`))
	require.NoError(t, err)
	require.JSONEq(t, `{"id":"a","x":[1]}`, string(*got.Current))
	require.Nil(t, got.Previous)
	require.Equal(t, int64(3), *got.Metadata.LSN)
	plain := `{"id":"plain","current":{"id":"x"},"metadata":null}`
	got, err = decodeChangeFeedItem[json.RawMessage]([]byte(plain))
	require.NoError(t, err)
	require.JSONEq(t, plain, string(*got.Current), "a plain document keeps its reserved-name properties")
	require.Nil(t, got.Previous)
	require.Nil(t, got.Metadata)
	calls := 0
	modelDecodeHook = func() error { calls++; return nil }
	t.Cleanup(func() { modelDecodeHook = nil })
	strict, err := decodeChangeFeedItem[callbackModel]([]byte(`{"current":{},"previous":7,"metadata":{"operationType":"delete"}}`))
	require.NoError(t, err, "an empty image must not reach a model that cannot decode {}")
	require.Nil(t, strict.Current)
	require.Equal(t, callbackModel(7), *strict.Previous)
	require.Equal(t, 1, calls)
}

func TestChangeFeedPagerDecodeFailureRetainsCheckpoint(t *testing.T) {
	cursor := &testChangeFeedCursor{calls: 2, items: [][]byte{
		[]byte(`{"current":{"id":"good"}}`), []byte(`{"current":{"id":7}}`),
	}}
	pager := &ChangeFeedPager[struct {
		ID string `json:"id"`
	}]{client: newTestContainer(t).database.client, cursor: cursor}
	page, err := pager.NextPage(t.Context())
	require.Zero(t, page)
	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeSerializationFailed, cosmosErr.Code)
	require.Contains(t, cosmosErr.Message, "index 1")
	require.False(t, pager.More())
	token, err := pager.ContinuationToken(t.Context())
	require.NoError(t, err, "a checkpoint must allow skipping the undecodable page")
	require.Equal(t, "checkpoint-3", token)
	_, err = pager.NextPage(t.Context())
	require.Error(t, err)
	require.Equal(t, 3, cursor.calls)
	require.NoError(t, pager.Close())
	require.Equal(t, 1, cursor.closed)
}

func TestChangeFeedPreservesRawEnvelopesAndMetadata(t *testing.T) {
	items := []string{
		`{"current":{"id":"one","large":9007199254740993},"metadata":{"operationType":"create"},"future":[1,true]}`,
		`{"current":{"id":"two"},"previous":{"id":"two","value":1},"metadata":{"operationType":"replace","lsn":9007199254740993}}`,
		`{"previous":{"id":"three"},"metadata":{"operationType":"delete"},"current":null}`,
	}
	body := []byte(`{"Documents":[` + items[0] + `,` + items[1] + `,` + items[2] + `],"_count":3}`)
	response := changeFeedPage{
		Response: Response{StatusCode: 200, SubStatus: 1, AttemptCount: 2, RequestCharge: 3.5,
			ActivityID: "change-activity", Diagnostics: &Diagnostics{StatusCode: 200, AttemptCount: 2}},
		ETag: "position", SessionToken: "0:2",
	}
	page, err := decodeChangeFeedPage(body, response)
	require.NoError(t, err)
	require.Equal(t, response.Response, page.Response)
	require.Equal(t, response.ETag, page.ETag)
	require.Equal(t, response.SessionToken, page.SessionToken)
	require.Len(t, page.Items, 3)
	clear(body)
	for i, item := range page.Items {
		require.Equal(t, items[i], string(item), "raw envelopes must not borrow or unwrap the page")
	}
	for _, body := range []string{"", `{"Documents":[]}`} {
		page, err := decodeChangeFeedPage([]byte(body), response)
		require.NoError(t, err)
		require.Empty(t, page.Items)
		require.Equal(t, response.Response, page.Response)
	}
	for _, body := range []string{`{`, `null`, `{}`, `{"Documents":null}`, `{"Documents":{}}`, `[]`} {
		page, err := decodeChangeFeedPage([]byte(body), response)
		require.Zero(t, page)
		var cosmosErr *Error
		require.ErrorAs(t, err, &cosmosErr)
		require.Equal(t, CodeSerializationFailed, cosmosErr.Code)
		require.Equal(t, response.RequestCharge, cosmosErr.RequestCharge)
		require.Equal(t, response.ActivityID, cosmosErr.ActivityID)
		require.Equal(t, response.StatusCode, cosmosErr.StatusCode)
		require.Equal(t, response.SubStatus, cosmosErr.SubStatus)
		require.Equal(t, response.AttemptCount, cosmosErr.AttemptCount)
		require.Equal(t, response.ETag, cosmosErr.ETag)
		require.Equal(t, response.SessionToken, cosmosErr.SessionToken)
		require.Same(t, response.Diagnostics, cosmosErr.Diagnostics)
		require.NotNil(t, errors.Unwrap(err))
	}
}

func TestChangeFeedCancellationDuringConversion(t *testing.T) {
	for _, items := range []int{1, 2} {
		t.Run(fmt.Sprint(items), func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			hooks := 0
			modelDecodeHook = func() error { hooks++; cancel(); return nil }
			t.Cleanup(func() { modelDecodeHook = nil })
			raw := make([][]byte, items)
			for i := range raw {
				raw[i] = []byte(`{"current":1}`)
			}
			cursor := &testChangeFeedCursor{calls: 2, items: raw, response: Response{RequestCharge: 3}}
			pager := &ChangeFeedPager[callbackModel]{client: newTestContainer(t).database.client, cursor: cursor}
			page, err := pager.NextPage(ctx)
			require.Zero(t, page)
			require.ErrorIs(t, err, context.Canceled)
			var failure *Error
			require.ErrorAs(t, err, &failure)
			require.Equal(t, CodeOperationCancelled, failure.Code)
			require.Equal(t, float64(3), failure.RequestCharge)
			require.Equal(t, 1, hooks, "decoding must stop after cancellation")
			require.False(t, pager.More())
			require.Equal(t, 1, cursor.closed)
		})
	}
}

func TestChangeFeedModelHookReentry(t *testing.T) {
	for _, action := range []string{"more", "next", "checkpoint", "pager close", "client close", "close then fail"} {
		t.Run(action, func(t *testing.T) {
			client := newTestContainer(t).database.client
			cursor := &testChangeFeedCursor{calls: 2, items: [][]byte{[]byte(`{"current":1}`)}}
			pager := &ChangeFeedPager[callbackModel]{client: client, cursor: cursor}
			defer func() { require.NoError(t, pager.Close()) }()
			sentinel := errors.New("conversion failed")
			modelDecodeHook = func() error {
				switch action {
				case "more":
					require.True(t, pager.More())
				case "next":
					page, err := pager.NextPage(t.Context())
					require.Zero(t, page)
					require.ErrorContains(t, err, "conversion is in progress")
				case "checkpoint":
					token, err := pager.ContinuationToken(t.Context())
					require.Empty(t, token)
					require.ErrorContains(t, err, "conversion is in progress")
				case "pager close", "close then fail":
					require.NoError(t, pager.Close())
				case "client close":
					require.NoError(t, client.Close())
				}
				if action == "close then fail" {
					return sentinel
				}
				return nil
			}
			t.Cleanup(func() { modelDecodeHook = nil })
			done := make(chan struct{})
			go func() {
				defer close(done)
				page, err := pager.NextPage(t.Context())
				if action == "close then fail" {
					require.ErrorIs(t, err, sentinel)
					require.Zero(t, page)
				} else {
					require.NoError(t, err)
					require.Len(t, page.Items, 1)
					require.Equal(t, callbackModel(1), *page.Items[0].Current)
				}
			}()
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("model hook deadlocked")
			}
			require.Equal(t, 3, cursor.calls)
			if action == "pager close" || action == "close then fail" {
				require.False(t, pager.More())
				require.Equal(t, 1, cursor.closed)
				_, err := pager.ContinuationToken(t.Context())
				require.Error(t, err)
			}
		})
	}
}
