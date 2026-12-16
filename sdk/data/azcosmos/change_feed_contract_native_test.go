// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

// cSpell:ignore colls

package azcosmos

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func changeFeedContractRaw(value string) *json.RawMessage {
	raw := json.RawMessage(value)
	return &raw
}

// changeFeedContractReplace keeps the large integer as raw JSON to prove decoding loses no precision.
var changeFeedContractReplace = []ChangeFeedItem[json.RawMessage]{{
	Current:  changeFeedContractRaw(`{"id":"second","n":9007199254740993}`),
	Previous: changeFeedContractRaw(`{"id":"second","n":1}`),
	Metadata: &ChangeFeedMetadata{OperationType: "replace"},
}}

func changeFeedContractID(t *testing.T, item ChangeFeedItem[json.RawMessage]) string {
	t.Helper()
	require.NotNil(t, item.Current)
	var document struct {
		ID string `json:"id"`
	}
	require.NoError(t, json.Unmarshal(*item.Current, &document))
	return document.ID
}

// This scripted service exercises the shipped driver's ABI, not service change-log fidelity.
type changeFeedContractService struct {
	mu             sync.Mutex
	url            string
	ranges         int
	rangeBoundary  string
	rangeItems     bool
	idleFirst      bool
	headers        []http.Header
	unexpected     []string
	failureStatus  int
	containerReads atomic.Int64
	routingReads   atomic.Int64
	routingHook    func(http.ResponseWriter, *http.Request) bool
	splitChildren  bool
}

func newChangeFeedContractService(t *testing.T, ranges int, idleFirst bool) *changeFeedContractService {
	t.Helper()
	service := &changeFeedContractService{ranges: ranges, idleFirst: idleFirst}
	server := httptest.NewUnstartedServer(http.HandlerFunc(service.serveHTTP))
	server.Config.Protocols = new(http.Protocols)
	server.Config.Protocols.SetHTTP1(true)
	server.Config.Protocols.SetUnencryptedHTTP2(true)
	server.Start()
	service.mu.Lock()
	service.url = server.URL
	service.mu.Unlock()
	t.Cleanup(func() {
		server.Close()
		service.mu.Lock()
		defer service.mu.Unlock()
		require.Empty(t, service.unexpected, "the fixture must handle every observed native request")
	})
	return service
}

func (s *changeFeedContractService) container(t *testing.T, id string) *ContainerClient {
	t.Helper()
	credential, err := NewKeyCredential(emulatorKey)
	require.NoError(t, err)
	s.mu.Lock()
	endpoint := s.url
	s.mu.Unlock()
	client, err := NewClientWithKey(t.Context(), endpoint, credential, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	container, err := client.NewContainer(t.Context(), "db", id)
	require.NoError(t, err)
	return container
}

func (s *changeFeedContractService) observed() []http.Header {
	s.mu.Lock()
	defer s.mu.Unlock()
	headers := make([]http.Header, len(s.headers))
	for i, header := range s.headers {
		headers[i] = header.Clone()
	}
	return headers
}

func (s *changeFeedContractService) setRoutingHook(hook func(http.ResponseWriter, *http.Request) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.routingHook = hook
}

// setPhysicalRanges changes the scripted topology between reads.
func (s *changeFeedContractService) setPhysicalRanges(count int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ranges = count
}

func changeFeedContractRangeID(header http.Header) string {
	rangeID := header.Get("x-ms-documentdb-partitionkeyrangeid")
	if separator := strings.LastIndexByte(rangeID, ','); separator >= 0 {
		return rangeID[separator+1:]
	}
	return rangeID
}

func changeFeedContractEPKPrefixSplit(t *testing.T, start, end string) string {
	t.Helper()
	require.NotEmpty(t, start)
	require.Equal(t, start+"FF", end, "prefix EPK range must use the native upper-bound suffix")
	return start + "80"
}

func (s *changeFeedContractService) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.UserAgent() == "" {
		w.WriteHeader(http.StatusOK)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("x-ms-request-charge", "3.5")
	w.Header().Set("x-ms-activity-id", "44444444-4444-4444-8444-444444444444")
	w.Header().Set("x-ms-session-token", "0:2")
	switch {
	case r.URL.Path == "/" || r.URL.Path == "":
		s.mu.Lock()
		endpoint := s.url
		s.mu.Unlock()
		_, _ = fmt.Fprintf(w, `{"id":"scripted-account","_rid":"scripted-account","_self":"",
			"continuousBackupEnabled":true,"writableLocations":[{"name":"East US","databaseAccountEndpoint":%q}],
			"readableLocations":[{"name":"East US","databaseAccountEndpoint":%q}]}`, endpoint+"/", endpoint+"/")
	case strings.HasSuffix(r.URL.Path, "/pkranges"):
		s.routingReads.Add(1)
		s.mu.Lock()
		hook := s.routingHook
		s.mu.Unlock()
		if hook != nil && hook(w, r) {
			return
		}
		s.mu.Lock()
		count, splitChildren, boundary := s.ranges, s.splitChildren, s.rangeBoundary
		s.mu.Unlock()
		position := fmt.Sprintf("ranges-position-%d", count)
		w.Header().Set("ETag", position)
		if r.Header.Get("If-None-Match") == position {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		ranges := []map[string]any{{"id": "0", "minInclusive": "", "maxExclusive": "FF"}}
		if splitChildren {
			ranges[0]["id"] = "parent"
		}
		if count == 2 {
			if boundary == "" {
				boundary = "80"
			}
			ranges[0]["maxExclusive"] = boundary
			ranges = append(ranges, map[string]any{"id": "1", "minInclusive": boundary, "maxExclusive": "FF"})
			if splitChildren {
				ranges[0]["id"], ranges[0]["parents"] = "left", []string{"parent"}
				ranges[1]["id"], ranges[1]["parents"] = "right", []string{"parent"}
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"PartitionKeyRanges": ranges})
	case strings.HasSuffix(r.URL.Path, "/docs"):
		s.mu.Lock()
		s.headers = append(s.headers, r.Header.Clone())
		failureStatus := s.failureStatus
		splitChildren, count := s.splitChildren, s.ranges
		s.mu.Unlock()
		if failureStatus != 0 {
			w.Header().Set("ETag", "failed-position")
			w.Header().Set("x-ms-retry-after-ms", "25")
			w.WriteHeader(failureStatus)
			code := "BadRequest"
			if failureStatus == http.StatusTooManyRequests {
				code = "TooManyRequests"
			}
			_, _ = fmt.Fprintf(w, `{"code":%q,"message":"scripted change-feed failure"}`, code)
			return
		}
		rangeID := r.Header.Get("x-ms-documentdb-partitionkeyrangeid")
		if splitChildren && count == 2 && changeFeedContractRangeID(r.Header) == "parent" {
			w.Header().Set("x-ms-substatus", "1002")
			w.WriteHeader(http.StatusGone)
			_, _ = fmt.Fprint(w, `{"code":"Gone","message":"synthetic physical range split"}`)
			return
		}
		if s.rangeItems {
			rangeID = changeFeedContractRangeID(r.Header)
			position := "position-" + rangeID
			w.Header().Set("ETag", position)
			if r.Header.Get("If-None-Match") == position || r.Header.Get("If-None-Match") == "*" {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			_, _ = fmt.Fprintf(w, `{"Documents":[{"current":{"id":"range-%s"}}],"_count":1}`, rangeID)
			return
		}
		idle := s.idleFirst && (rangeID == "0" || strings.HasSuffix(rangeID, ",0"))
		position := r.Header.Get("If-None-Match")
		w.Header().Set("ETag", "position-2")
		if idle || position == "position-2" {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if position == "*" {
			w.Header().Set("ETag", "position-0")
			w.WriteHeader(http.StatusNotModified)
			return
		}
		if position == "position-1" {
			_, _ = fmt.Fprint(w, `{"Documents":[{"current":{"id":"second","n":9007199254740993},"previous":{"id":"second","n":1},"metadata":{"operationType":"replace","future":true}}],"_count":1}`)
			return
		}
		w.Header().Set("ETag", "position-1")
		_, _ = fmt.Fprint(w, `{"Documents":[{"current":{"id":"first"},"metadata":{"operationType":"create"}}],"_count":1}`)
	case strings.Contains(r.URL.Path, "/colls/"):
		s.containerReads.Add(1)
		rid := "AQIDBAUGBwg="
		id := "items"
		if strings.HasSuffix(r.URL.Path, "/other") {
			rid, id = "AQIDBAgHBgU=", "other"
		}
		definition := `{"paths":["/key"],"kind":"Hash","version":2}`
		if strings.HasSuffix(r.URL.Path, "/hierarchical") {
			id, rid = "hierarchical", "AQIDBAkKCww="
			definition = `{"paths":["/tenant","/category","/key"],"kind":"MultiHash","version":2}`
		}
		_, _ = fmt.Fprintf(w, `{"id":%q,"_rid":%q,"_self":"","_etag":"container-position",
			"partitionKey":%s}`, id, rid, definition)
	default:
		s.mu.Lock()
		s.unexpected = append(s.unexpected, r.Method+" "+r.URL.String())
		s.mu.Unlock()
		http.Error(w, "unexpected scripted request", http.StatusInternalServerError)
	}
}

func TestNativeChangeFeedCheckpointResumeOnFreshClient(t *testing.T) {
	for _, full := range []bool{false, true} {
		t.Run(fmt.Sprintf("full-%t", full), func(t *testing.T) {
			service := newChangeFeedContractService(t, 1, false)
			container := service.container(t, "items")
			scope := NewFeedScopeForPartitionKey(NewPartitionKeyString("partition"))
			if full {
				scope = NewFeedScopeForFullContainer()
			}
			pager := container.NewChangeFeedPager[json.RawMessage](scope, NewChangeFeedStartFromBeginning(), &ChangeFeedOptions{
				Feed: FeedOptions{PageSizeHint: 7}, SessionToken: "0:1",
			})
			defer func() { require.NoError(t, pager.Close()) }()
			require.Empty(t, service.observed(), "construction must not fetch a page")
			page, err := pager.NextPage(t.Context())
			require.NoError(t, err)
			require.Equal(t, []ChangeFeedItem[json.RawMessage]{{Current: changeFeedContractRaw(`{"id":"first"}`), Metadata: &ChangeFeedMetadata{OperationType: "create"}}}, page.Items)
			charge := 3.5
			if !full {
				charge += 3.5
			}
			require.Equal(t, charge, page.RequestCharge, "include the additional scope-metadata read")
			token, err := pager.ContinuationToken(t.Context())
			require.NoError(t, err)
			require.True(t, strings.HasPrefix(token, "c2."), "new checkpoints must use the current native format")
			observed := len(service.observed())
			repeated, err := pager.ContinuationToken(t.Context())
			require.NoError(t, err)
			require.Equal(t, token, repeated)
			require.Len(t, service.observed(), observed, "checkpointing must not read changes")
			require.NoError(t, pager.Close())
			require.NoError(t, container.database.client.Close())

			fresh := service.container(t, "items")
			resumed := fresh.NewChangeFeedPager[json.RawMessage](scope, NewChangeFeedStartFromNow(), &ChangeFeedOptions{
				Feed: FeedOptions{PageSizeHint: 7, ContinuationToken: token}, SessionToken: "0:1",
			})
			defer func() { require.NoError(t, resumed.Close()) }()
			page, err = resumed.NextPage(t.Context())
			require.NoError(t, err)
			require.Equal(t, changeFeedContractReplace, page.Items)
			require.EqualValues(t, "position-2", page.ETag)
			require.Equal(t, SessionToken("0:2"), page.SessionToken)
			page, err = resumed.NextPage(t.Context())
			require.NoError(t, err)
			require.Equal(t, http.StatusNotModified, page.StatusCode)
			require.Empty(t, page.Items)
			require.True(t, resumed.More())
			idleToken, err := resumed.ContinuationToken(t.Context())
			require.NoError(t, err)
			require.True(t, strings.HasPrefix(idleToken, "c2."), "resumed checkpoints must remain current")
			for _, header := range service.observed() {
				require.Equal(t, "7", header.Get("x-ms-max-item-count"))
				require.NotEmpty(t, header.Get("A-IM"))
			}

			legacyToken := "c1." + strings.TrimPrefix(token, "c2.")
			legacy := service.container(t, "items").NewChangeFeedPager[json.RawMessage](scope, NewChangeFeedStartFromNow(), &ChangeFeedOptions{
				Feed: FeedOptions{PageSizeHint: 7, ContinuationToken: legacyToken}, SessionToken: "0:1",
			})
			defer func() { require.NoError(t, legacy.Close()) }()
			page, err = legacy.NextPage(t.Context())
			require.NoError(t, err, "the native driver must continue to decode supported c1 checkpoints")
			require.Equal(t, changeFeedContractReplace, page.Items)
		})
	}
}

func TestNativeChangeFeedCheckpointPreservesUntouchedRangeStart(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	service.rangeItems = true
	container := service.container(t, "items")
	pager := container.NewChangeFeedPager[json.RawMessage](NewFeedScopeForFullContainer(),
		NewChangeFeedStartFromBeginning(), nil)
	page, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	first := changeFeedContractID(t, page.Items[0])
	require.Contains(t, []string{"range-0", "range-1"}, first)
	initialHeaders := service.observed()
	require.Len(t, initialHeaders, 1, "the other physical range must remain untouched before checkpointing")
	firstRange := changeFeedContractRangeID(initialHeaders[0])
	require.NotEmpty(t, firstRange)
	token, err := pager.ContinuationToken(t.Context())
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(token, "c2."), "new checkpoints must preserve the start state in c2")
	require.NoError(t, pager.Close())
	require.NoError(t, container.database.client.Close())

	resumed := service.container(t, "items").NewChangeFeedPager[json.RawMessage](NewFeedScopeForFullContainer(),
		NewChangeFeedStartFromNow(), &ChangeFeedOptions{Feed: FeedOptions{ContinuationToken: token}})
	defer func() { require.NoError(t, resumed.Close()) }()
	beforeResume := len(service.observed())
	var resumedIDs []string
	for range 4 {
		page, err = resumed.NextPage(t.Context())
		require.NoError(t, err)
		for _, item := range page.Items {
			resumedIDs = append(resumedIDs, changeFeedContractID(t, item))
		}
		if len(resumedIDs) != 0 {
			break
		}
	}
	expected := "range-0"
	if first == expected {
		expected = "range-1"
	}
	require.Contains(t, resumedIDs, expected,
		"the checkpoint must retain the original beginning start for a range not yet delivered")
	resumedHeaders := service.observed()[beforeResume:]
	require.NotEmpty(t, resumedHeaders)
	for _, header := range resumedHeaders {
		if changeFeedContractRangeID(header) == firstRange {
			continue
		}
		require.Empty(t, header.Get("If-None-Match"),
			"the checkpoint's Beginning start must override the supplied Now start for untouched ranges")
		return
	}
	t.Fatal("resume did not request the untouched physical range")
}

func TestNativeChangeFeedCheckpointSurvivesThrottledPage(t *testing.T) {
	service := newChangeFeedContractService(t, 1, false)
	container := service.container(t, "items")
	scope := NewFeedScopeForFullContainer()
	start := NewChangeFeedStartFromBeginning()
	pager := container.NewChangeFeedPager[json.RawMessage](scope, start, &ChangeFeedOptions{
		Operation: OperationOptions{ThrottlingRetry: ThrottlingRetryOptions{MaxRetryCount: to(uint32(0))}},
	})
	t.Cleanup(func() { require.NoError(t, pager.Close()) })
	first, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	require.Len(t, first.Items, 1)
	require.EqualValues(t, "position-1", first.ETag)
	token, err := pager.ContinuationToken(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, token)

	service.mu.Lock()
	service.failureStatus = http.StatusTooManyRequests
	service.mu.Unlock()
	_, err = pager.NextPage(t.Context())
	var throttled *Error
	require.ErrorAs(t, err, &throttled)
	require.Equal(t, http.StatusTooManyRequests, throttled.StatusCode)
	require.EqualValues(t, "failed-position", throttled.ETag)
	require.False(t, pager.More())
	_, err = pager.ContinuationToken(t.Context())
	require.Error(t, err, "a failed pager cannot produce a new checkpoint")
	require.NoError(t, pager.Close())
	require.NoError(t, container.database.client.Close())

	service.mu.Lock()
	service.failureStatus = 0
	service.mu.Unlock()
	resumed := service.container(t, "items").NewChangeFeedPager[json.RawMessage](scope, start,
		&ChangeFeedOptions{Feed: FeedOptions{ContinuationToken: token}})
	t.Cleanup(func() { require.NoError(t, resumed.Close()) })
	page, err := resumed.NextPage(t.Context())
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	require.Equal(t, "second", changeFeedContractID(t, page.Items[0]))
	idle, err := resumed.NextPage(t.Context())
	require.NoError(t, err)
	require.Equal(t, http.StatusNotModified, idle.StatusCode)
	require.Empty(t, idle.Items)
}

func TestNativeChangeFeedIdleRangeDoesNotEndContainer(t *testing.T) {
	service := newChangeFeedContractService(t, 2, true)
	pager := service.container(t, "items").NewChangeFeedPager[json.RawMessage](NewFeedScopeForFullContainer(),
		NewChangeFeedStartFromBeginning(), nil)
	defer func() { require.NoError(t, pager.Close()) }()
	idle, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	require.Equal(t, http.StatusNotModified, idle.StatusCode)
	require.True(t, pager.More())
	page, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	require.Len(t, page.Items, 1, "an idle range must not discard another range's pending changes")
}

func TestNativeChangeFeedCheckpointCompatibility(t *testing.T) {
	service := newChangeFeedContractService(t, 1, false)
	pager := service.container(t, "items").NewChangeFeedPager[json.RawMessage](NewFeedScopeForFullContainer(),
		NewChangeFeedStartFromBeginning(), nil)
	_, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	token, err := pager.ContinuationToken(t.Context())
	require.NoError(t, err)
	require.NoError(t, pager.Close())
	for _, tt := range []struct {
		name, id string
		mode     ChangeFeedMode
		token    string
	}{
		{"mode", "items", ChangeFeedModeAllVersionsAndDeletes, token},
		{"container", "other", ChangeFeedModeLatestVersion, token},
		{"malformed", "items", ChangeFeedModeLatestVersion, "not a native token"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			incompatible := service.container(t, tt.id).NewChangeFeedPager[json.RawMessage](NewFeedScopeForFullContainer(),
				NewChangeFeedStartFromNow(), &ChangeFeedOptions{Mode: tt.mode, Feed: FeedOptions{ContinuationToken: tt.token}})
			defer func() { require.NoError(t, incompatible.Close()) }()
			before := len(service.observed())
			page, err := incompatible.NextPage(t.Context())
			require.Zero(t, page)
			var cosmosErr *Error
			require.ErrorAs(t, err, &cosmosErr)
			require.False(t, cosmosErr.FromWire, "compatibility must be decided by the native planner")
			require.False(t, incompatible.More())
			require.Len(t, service.observed(), before, "incompatible checkpoints must not fetch a page")
		})
	}
}

func TestNativeChangeFeedModeAndStartOnWire(t *testing.T) {
	for _, tt := range []struct {
		name, aim, position, timestamp string
		mode                           ChangeFeedMode
		start                          ChangeFeedStartFrom
	}{
		{"latest beginning", "Incremental Feed", "", "", ChangeFeedModeLatestVersion, NewChangeFeedStartFromBeginning()},
		{"latest now", "Incremental Feed", "*", "", ChangeFeedModeLatestVersion, NewChangeFeedStartFromNow()},
		{"latest time", "Incremental Feed", "", "Fri, 02 Jan 2026 03:04:05 GMT", ChangeFeedModeLatestVersion,
			NewChangeFeedStartFromPointInTime(time.Date(2026, 1, 2, 3, 4, 5, 123, time.UTC))},
		{"all versions now", "Full-Fidelity Feed", "*", "", ChangeFeedModeAllVersionsAndDeletes, NewChangeFeedStartFromNow()},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service := newChangeFeedContractService(t, 1, false)
			scope := NewFeedScopeForFullContainer()
			pager := service.container(t, "items").NewChangeFeedPager[json.RawMessage](scope, tt.start, &ChangeFeedOptions{Mode: tt.mode})
			defer func() { require.NoError(t, pager.Close()) }()
			_, err := pager.NextPage(t.Context())
			require.NoError(t, err)
			headers := service.observed()
			require.NotEmpty(t, headers)
			require.Equal(t, tt.aim, headers[len(headers)-1].Get("A-IM"))
			require.Equal(t, tt.position, headers[0].Get("If-None-Match"))
			require.Equal(t, tt.timestamp, headers[0].Get("If-Modified-Since"))
			token, err := pager.ContinuationToken(t.Context())
			require.NoError(t, err)
			require.NotEmpty(t, token)
			require.NoError(t, pager.Close())
			resumed := service.container(t, "items").NewChangeFeedPager[json.RawMessage](scope, NewChangeFeedStartFromBeginning(),
				&ChangeFeedOptions{Mode: tt.mode, Feed: FeedOptions{ContinuationToken: token}})
			defer func() { require.NoError(t, resumed.Close()) }()
			_, err = resumed.NextPage(t.Context())
			require.NoError(t, err, "saved positions must override a structurally valid supplied start")
		})
	}
}

func TestNativeChangeFeedAllVersionsPrimesEveryRange(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	pager := service.container(t, "items").NewChangeFeedPager[json.RawMessage](NewFeedScopeForFullContainer(),
		NewChangeFeedStartFromNow(), &ChangeFeedOptions{Mode: ChangeFeedModeAllVersionsAndDeletes})
	defer func() { require.NoError(t, pager.Close()) }()
	_, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	primed := make(map[string]bool)
	for _, header := range service.observed() {
		if header.Get("If-None-Match") == "*" {
			primed[header.Get("x-ms-documentdb-partitionkeyrangeid")] = true
		}
	}
	require.Len(t, primed, 2, "all ranges must have concrete positions before the first delivered page")
	token, err := pager.ContinuationToken(t.Context())
	require.NoError(t, err)
	require.NotEmpty(t, token)
}

func TestNativeChangeFeedAllVersionsStartRejectionComesFromService(t *testing.T) {
	for _, start := range []ChangeFeedStartFrom{
		NewChangeFeedStartFromBeginning(),
		NewChangeFeedStartFromPointInTime(time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)),
	} {
		service := newChangeFeedContractService(t, 1, false)
		service.mu.Lock()
		service.failureStatus = http.StatusBadRequest
		service.mu.Unlock()
		pager := service.container(t, "items").NewChangeFeedPager[json.RawMessage](NewFeedScopeForFullContainer(), start,
			&ChangeFeedOptions{Mode: ChangeFeedModeAllVersionsAndDeletes})
		page, err := pager.NextPage(t.Context())
		require.Zero(t, page)
		var cosmosErr *Error
		require.ErrorAs(t, err, &cosmosErr)
		require.True(t, cosmosErr.FromWire, "Go must not impose its own mode/start policy")
		require.Equal(t, CodeBadRequest, cosmosErr.Code)
		require.NotEmpty(t, service.observed())
		require.False(t, pager.More())
		require.NoError(t, pager.Close())
	}
}

func TestNativeChangeFeedForwardsHierarchicalKeys(t *testing.T) {
	for _, tt := range []struct {
		name, wire string
		key        PartitionKey
	}{
		{"prefix", `["tenant"]`, NewPartitionKeyString("tenant")},
		{"complete", `["tenant","category","item"]`, NewPartitionKeyString("tenant").AppendString("category").AppendString("item")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			service := newChangeFeedContractService(t, 2, false)
			pager := service.container(t, "hierarchical").NewChangeFeedPager[json.RawMessage](NewFeedScopeForPartitionKey(tt.key),
				NewChangeFeedStartFromBeginning(), nil)
			defer func() { require.NoError(t, pager.Close()) }()
			_, err := pager.NextPage(t.Context())
			require.NoError(t, err)
			headers := service.observed()
			require.NotEmpty(t, headers)
			if tt.name == "prefix" {
				require.NotEmpty(t, headers[0].Get("x-ms-start-epk"), "prefix headers: %v", headers[0])
				require.NotEmpty(t, headers[0].Get("x-ms-end-epk"), "prefix headers: %v", headers[0])
				require.Empty(t, headers[0].Get("x-ms-documentdb-partitionkey"))
				return
			}
			require.JSONEq(t, tt.wire, headers[0].Get("x-ms-documentdb-partitionkey"),
				"forward the logical key; this fixture does not certify prefix fan-out")
		})
	}
}

func TestNativeChangeFeedHierarchicalPrefixSpansPhysicalRanges(t *testing.T) {
	key := NewPartitionKeyString("tenant")
	probe := newChangeFeedContractService(t, 1, false)
	probePager := probe.container(t, "hierarchical").NewChangeFeedPager[json.RawMessage](NewFeedScopeForPartitionKey(key), NewChangeFeedStartFromBeginning(), nil)
	_, err := probePager.NextPage(t.Context())
	require.NoError(t, err)
	probeHeaders := probe.observed()
	require.Len(t, probeHeaders, 1)
	prefixStart := probeHeaders[0].Get("x-ms-start-epk")
	prefixEnd := probeHeaders[0].Get("x-ms-end-epk")
	split := changeFeedContractEPKPrefixSplit(t, prefixStart, prefixEnd)
	require.NoError(t, probePager.Close())

	service := newChangeFeedContractService(t, 2, false)
	service.rangeBoundary = split
	service.rangeItems = true
	pager := service.container(t, "hierarchical").NewChangeFeedPager[json.RawMessage](NewFeedScopeForPartitionKey(key), NewChangeFeedStartFromBeginning(), nil)
	defer func() { require.NoError(t, pager.Close()) }()

	bounds := make(map[string][2]string)
	for range 8 {
		_, err = pager.NextPage(t.Context())
		require.NoError(t, err)
		for _, header := range service.observed() {
			require.Empty(t, header.Get("x-ms-documentdb-partitionkey"))
			rangeID := changeFeedContractRangeID(header)
			require.NotEmpty(t, rangeID)
			bounds[rangeID] = [2]string{
				header.Get("x-ms-start-epk"),
				header.Get("x-ms-end-epk"),
			}
		}
		if len(bounds) == 2 {
			break
		}
	}
	require.Equal(t, map[string][2]string{
		"0": {prefixStart, split},
		"1": {split, prefixEnd},
	}, bounds, "the HPK prefix must fan out across every intersecting physical range")
}

func TestNativeChangeFeedInitialFanOutLimit(t *testing.T) {
	service := newChangeFeedContractService(t, 2, false)
	pager := service.container(t, "items").NewChangeFeedPager[json.RawMessage](NewFeedScopeForFullContainer(),
		NewChangeFeedStartFromBeginning(), &ChangeFeedOptions{Feed: FeedOptions{MaxFanOut: 1}})
	defer func() { require.NoError(t, pager.Close()) }()
	page, err := pager.NextPage(t.Context())
	require.Zero(t, page)
	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.False(t, cosmosErr.FromWire)
	require.False(t, pager.More())
	require.Empty(t, service.observed(), "the native planner must apply its fan-out limit")
}

func TestNativeChangeFeedWireErrorAndSetupCharge(t *testing.T) {
	for _, full := range []bool{false, true} {
		service := newChangeFeedContractService(t, 1, false)
		service.mu.Lock()
		service.failureStatus = http.StatusBadRequest
		service.mu.Unlock()
		scope := NewFeedScopeForFullContainer()
		if !full {
			scope = NewFeedScopeForPartitionKey(NewPartitionKeyString("partition"))
		}
		pager := service.container(t, "items").NewChangeFeedPager[json.RawMessage](scope, NewChangeFeedStartFromBeginning(), nil)
		page, err := pager.NextPage(t.Context())
		require.Zero(t, page)
		var cosmosErr *Error
		require.ErrorAs(t, err, &cosmosErr)
		require.Equal(t, CodeBadRequest, cosmosErr.Code)
		require.Equal(t, http.StatusBadRequest, cosmosErr.StatusCode)
		require.True(t, cosmosErr.FromWire)
		charge := 3.5
		if !full {
			charge += 3.5
		}
		require.Equal(t, charge, cosmosErr.RequestCharge)
		require.Equal(t, "44444444-4444-4444-8444-444444444444", cosmosErr.ActivityID)
		require.Equal(t, SessionToken("0:2"), cosmosErr.SessionToken)
		require.EqualValues(t, "failed-position", cosmosErr.ETag)
		require.Equal(t, 25*time.Millisecond, cosmosErr.RetryAfter)
		require.Equal(t, `{"code":"BadRequest","message":"scripted change-feed failure"}`, string(cosmosErr.Body))
		require.NotNil(t, cosmosErr.Diagnostics)
		require.GreaterOrEqual(t, cosmosErr.AttemptCount, uint32(1))
		require.False(t, pager.More())
		require.NoError(t, pager.Close())
	}
}

func TestNativeChangeFeedCompletionCancellationRace(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusNotModified} {
		t.Run(fmt.Sprintf("status-%d", status), func(t *testing.T) {
			service := newChangeFeedContractService(t, 1, false)
			pager := service.container(t, "items").NewChangeFeedPager[json.RawMessage](NewFeedScopeForFullContainer(),
				NewChangeFeedStartFromBeginning(), nil)
			defer func() { require.NoError(t, pager.Close()) }()
			_, err := pager.NextPage(t.Context())
			require.NoError(t, err)
			if status == http.StatusNotModified {
				_, err = pager.NextPage(t.Context())
				require.NoError(t, err)
			}
			cursor, ok := pager.cursor.(*nativeChangeFeedCursor)
			require.True(t, ok)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			delivered := false
			cursor.beforeCompletionWait = func(waiter chan cursorDelivery) {
				select {
				case completion := <-waiter:
					waiter <- completion
					delivered = true
					cancel()
				case <-ctx.Done():
				}
			}
			page, err := pager.NextPage(ctx)
			require.True(t, delivered, "completion and cancellation must both be ready")
			require.Zero(t, page)
			require.ErrorIs(t, err, context.Canceled)
			var cosmosErr *Error
			require.ErrorAs(t, err, &cosmosErr)
			require.Equal(t, CodeOperationCancelled, cosmosErr.Code)
			require.Equal(t, status, cosmosErr.StatusCode)
			require.Equal(t, 3.5, cosmosErr.RequestCharge)
			require.Equal(t, "44444444-4444-4444-8444-444444444444", cosmosErr.ActivityID)
			require.EqualValues(t, "position-2", cosmosErr.ETag)
			require.Equal(t, SessionToken("0:2"), cosmosErr.SessionToken)
			require.NotNil(t, cosmosErr.Diagnostics)
			require.GreaterOrEqual(t, cosmosErr.AttemptCount, uint32(1))
			require.False(t, pager.More())
			require.Nil(t, cursor.handle)
		})
	}
}

func TestNativeChangeFeedCancelledCheckpointWaitsForCleanup(t *testing.T) {
	service := newChangeFeedContractService(t, 1, false)
	clientContainer := service.container(t, "items")
	client := clientContainer.database.client
	pager := clientContainer.NewChangeFeedPager[json.RawMessage](NewFeedScopeForFullContainer(), NewChangeFeedStartFromBeginning(), nil)
	defer func() { require.NoError(t, pager.Close()) }()
	_, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	cursor, ok := pager.cursor.(*nativeChangeFeedCursor)
	require.True(t, ok)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type pendingDelivery struct {
		waiter chan cursorDelivery
		result cursorDelivery
	}
	held := make(chan pendingDelivery, 1)
	restore := func() {
		select {
		case delivery := <-held:
			delivery.waiter <- delivery.result
		default:
		}
	}
	defer restore()
	cursor.beforeCompletionWait = func(waiter chan cursorDelivery) {
		select {
		case completion := <-waiter:
			held <- pendingDelivery{waiter, completion}
			cancel()
		case <-ctx.Done():
		}
	}
	token, err := pager.ContinuationToken(ctx)
	require.Len(t, held, 1, "a real admitted checkpoint must be withheld")
	require.Empty(t, token)
	require.ErrorIs(t, err, context.Canceled)
	require.False(t, pager.More())
	cleanupStarted := make(chan struct{})
	client.driver.beforePendingWait = func() { close(cleanupStarted) }
	closed := make(chan error, 1)
	go func() { closed <- client.Close() }()
	select {
	case <-cleanupStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("client did not reach pending change-feed cleanup")
	}
	select {
	case err := <-closed:
		t.Fatalf("client closed before checkpoint delivery: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	restore()
	select {
	case err := <-closed:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("client did not finish after checkpoint delivery")
	}
	require.Nil(t, cursor.handle)
}

func TestDiagnosticsHandlerFirstFeedPageIncludesScopeSetup(t *testing.T) {
	service := newChangeFeedContractService(t, 1, false)
	recorder := &diagnosticsRecorder{}
	credential, err := NewKeyCredential(emulatorKey)
	require.NoError(t, err)
	client, err := NewClientWithKey(t.Context(), service.url, credential, &ClientOptions{DiagnosticsHandler: recorder.handle})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	container, err := client.NewContainer(t.Context(), "db", "items")
	require.NoError(t, err)
	scope := NewFeedScopeForPartitionKey(NewPartitionKeyString("pk"))
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	recorder.take()

	assertFirstPage := func(operation string, charge float64) {
		t.Helper()
		require.Greater(t, charge, 3.5, "the first page must include the scope-metadata read")
		events := recorder.take()
		require.Len(t, events, 1)
		require.Equal(t, operation, events[0].Operation)
		require.NoError(t, events[0].Error)
		require.NotNil(t, events[0].Diagnostics)
		require.Equal(t, charge, events[0].Diagnostics.TotalRequestCharge,
			"handler diagnostics must account for the same work as the page charge")
		require.GreaterOrEqual(t, events[0].Diagnostics.AttemptCount, uint32(2))
	}

	query := container.NewQueryItemsPager[json.RawMessage](NewQuery("SELECT * FROM c"), scope, nil)
	defer func() { require.NoError(t, query.Close()) }()
	page, err := query.NextPage(ctx)
	require.NoError(t, err)
	assertFirstPage("QueryItems", page.RequestCharge)

	feed := container.NewChangeFeedPager[json.RawMessage](scope, NewChangeFeedStartFromBeginning(), nil)
	defer func() { require.NoError(t, feed.Close()) }()
	changes, err := feed.NextPage(ctx)
	require.NoError(t, err)
	assertFirstPage("ReadChangeFeed", changes.RequestCharge)

	changes, err = feed.NextPage(ctx)
	require.NoError(t, err)
	events := recorder.take()
	require.Len(t, events, 1)
	require.Equal(t, changes.RequestCharge, events[0].Diagnostics.TotalRequestCharge, "later pages report only their own work")
}
