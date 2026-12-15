// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && ((darwin && !ios && arm64) || (linux && !android && (amd64 || arm64)))

// cSpell:ignore azsdk

package azcosmos

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/stretchr/testify/require"
)

func runtimeEmulatorContainer(t *testing.T, runtime *Runtime, defaults OperationOptions) *ContainerClient {
	t.Helper()
	endpoint, database, container := emulatorConfiguration(t)
	client, err := NewClientWithKey(t.Context(), endpoint, KeyCredential{accountKey: emulatorKey}, &ClientOptions{Runtime: runtime, Operation: defaults})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	result, err := client.NewContainer(t.Context(), database, container)
	require.NoError(t, err)
	return result
}

func TestEmulatorPatchTrackingAcrossApplicationRetries(t *testing.T) {
	container := emulatorContainer(t)
	id := uniqueItemID(t)
	pk := NewPartitionKeyString(id)
	_, err := container.CreateItem(t.Context(), pk, id, json.RawMessage(fmt.Sprintf(`{"id":%q,"pk":%q,"count":0}`, id, id)), nil)
	require.NoError(t, err)
	trackEmulatorItem(t, container, pk, id)
	var patch PatchOperations
	require.NoError(t, patch.AppendIncrement("/count", 1))
	options := &PatchItemOptions{
		Operation: OperationOptions{PatchStrategy: PatchStrategyServerSide},
		Strategy:  PatchStrategyClientSide, TrackingID: "00112233-4455-6677-8899-aabbccddeeff",
		MaxAttempts: to(uint8(3)), TrackingCapacity: to(uint16(8)), TrackingRetention: to(time.Hour),
	}
	for range 2 {
		response, err := container.PatchItem(t.Context(), pk, id, patch, options)
		require.NoError(t, err)
		require.Equal(t, options.TrackingID, response.PatchTrackingID)
	}
	response, err := container.ReadItem(t.Context(), pk, id, nil)
	require.NoError(t, err)
	var item map[string]any
	require.NoError(t, json.Unmarshal(response.Value, &item))
	require.Equal(t, float64(1), item["count"], "same tracking identity suppresses repeated application patch")
	require.Contains(t, item, "_azsdkPatchTracking")
	_, err = container.PatchItem(context.Background(), pk, "missing-"+id, patch, options)
	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, options.TrackingID, cosmosErr.PatchTrackingID)
}

type shortLivedIdentityCredential struct {
	identity string
	calls    atomic.Int32
}

func (c *shortLivedIdentityCredential) GetToken(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error) {
	c.calls.Add(1)
	return azcore.AccessToken{Token: c.identity, ExpiresOn: time.Now().Add(time.Second)}, nil
}

func TestEmulatorBinaryClientDefaultAndRequestOverride(t *testing.T) {
	endpoint, database, containerID := emulatorConfiguration(t)
	shared, err := NewRuntime(&RuntimeOptions{Operation: OperationOptions{
		BinaryEncoding: &BinaryEncodingOptions{Disabled: true},
	}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, shared.Close()) })
	client, err := NewClientWithKey(t.Context(), endpoint, KeyCredential{accountKey: emulatorKey}, &ClientOptions{Runtime: shared})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })
	container, err := client.NewContainer(t.Context(), database, containerID)
	require.NoError(t, err)
	id := uniqueItemID(t)
	pk := NewPartitionKeyString(id)
	_, err = container.CreateItem(t.Context(), pk, id, json.RawMessage(fmt.Sprintf(`{"id":%q,"pk":%q,"count":1}`, id, id)), nil)
	require.NoError(t, err)
	trackEmulatorItem(t, container, pk, id)
	response, err := container.ReadItem(t.Context(), pk, id, nil)
	require.NoError(t, err)
	require.True(t, json.Valid(response.Value), "default binary responses are converted to text")
	for _, encoding := range []*BinaryEncodingOptions{
		{}, {Disabled: true},
	} {
		response, err = container.ReadItem(t.Context(), pk, id, &ReadItemOptions{Operation: OperationOptions{BinaryEncoding: encoding}})
		require.NoError(t, err)
		require.True(t, json.Valid(response.Value))
	}
	textClient, err := NewClientWithKey(t.Context(), endpoint, KeyCredential{accountKey: emulatorKey},
		&ClientOptions{Runtime: shared, Operation: OperationOptions{BinaryEncoding: &BinaryEncodingOptions{Disabled: true}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, textClient.Close()) })
	textContainer, err := textClient.NewContainer(t.Context(), database, containerID)
	require.NoError(t, err)
	response, err = textContainer.ReadItem(t.Context(), pk, id, nil)
	require.NoError(t, err)
	require.True(t, json.Valid(response.Value))
	response, err = textContainer.ReadItem(t.Context(), pk, id, &ReadItemOptions{Operation: OperationOptions{BinaryEncoding: &BinaryEncodingOptions{}}})
	require.NoError(t, err)
	require.True(t, json.Valid(response.Value), "enabling binary at request scope still returns text")
}

func TestEmulatorSameAccountClientsShareCachedCredentials(t *testing.T) {
	endpoint, database, containerID := emulatorConfiguration(t)
	shared, err := NewRuntime(nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, shared.Close()) })
	firstCredential := &shortLivedIdentityCredential{identity: "emulator-client-a"}
	secondCredential := &shortLivedIdentityCredential{identity: "emulator-client-b"}
	first, err := NewClient(t.Context(), endpoint, firstCredential, &ClientOptions{Runtime: shared})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, first.Close()) })
	second, err := NewClient(t.Context(), endpoint, secondCredential, &ClientOptions{Runtime: shared})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, second.Close()) })
	require.NoError(t, first.initialize(t.Context()))
	require.NoError(t, second.initialize(t.Context()))
	readMissing := func(client *Client) {
		container, err := client.NewContainer(t.Context(), database, containerID)
		require.NoError(t, err)
		_, err = container.ReadItem(t.Context(), NewPartitionKeyString("missing"), uniqueItemID(t), nil)
		var serviceErr *Error
		require.ErrorAs(t, err, &serviceErr)
		require.Equal(t, CodeNotFound, serviceErr.Code)
	}
	readMissing(first)
	calls := firstCredential.calls.Load()
	require.NoError(t, first.Close())
	require.NoError(t, shared.Close())
	time.Sleep(1100 * time.Millisecond)
	readMissing(second)
	require.Greater(t, firstCredential.calls.Load(), calls, "native cache keeps the first resolved account credential")
}

func TestEmulatorDefaultRuntimeSharesSameAccountCredentials(t *testing.T) {
	endpoint, database, containerID := emulatorConfiguration(t)
	target, err := url.Parse(endpoint)
	require.NoError(t, err)
	proxy := httputil.NewSingleHostReverseProxy(target)
	// A fresh endpoint avoids global cache entries populated by unrelated tests.
	var proxyURL string
	proxy.ModifyResponse = func(response *http.Response) error {
		return rewriteQueryAccountResponse(response, proxyURL)
	}
	server := httptest.NewUnstartedServer(proxy)
	proxyURL = "http://" + server.Listener.Addr().String()
	server.Start()
	t.Cleanup(server.Close)

	firstCredential := &shortLivedIdentityCredential{identity: "default-runtime-client-a"}
	secondCredential := &shortLivedIdentityCredential{identity: "default-runtime-client-b"}
	first, err := NewClient(t.Context(), server.URL, firstCredential, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, first.Close()) })
	second, err := NewClient(t.Context(), server.URL, secondCredential, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, second.Close()) })
	require.Same(t, first.runtime, second.runtime)
	shared, err := defaultRuntime()
	require.NoError(t, err)
	require.Same(t, shared, first.runtime, "nil options must use the implicit process-wide runtime")

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	require.NoError(t, first.initialize(ctx))
	require.NoError(t, second.initialize(ctx))
	readMissing := func(client *Client) {
		container, err := client.NewContainer(t.Context(), database, containerID)
		require.NoError(t, err)
		_, err = container.ReadItem(ctx, NewPartitionKeyString("missing"), uniqueItemID(t), nil)
		var serviceErr *Error
		require.ErrorAs(t, err, &serviceErr)
		require.Equal(t, CodeNotFound, serviceErr.Code)
	}
	readMissing(first)
	firstCalls, secondCalls := firstCredential.calls.Load(), secondCredential.calls.Load()
	require.Positive(t, firstCalls)
	require.Positive(t, secondCalls, "each client's bootstrap initially uses its supplied credential")
	require.NoError(t, first.Close())
	time.Sleep(1100 * time.Millisecond)
	readMissing(second)
	require.Greater(t, firstCredential.calls.Load(), firstCalls, "cached container refreshes through its retained credential")
	require.Equal(t, secondCalls, secondCredential.calls.Load(), "cached container must not acquire a separate token from the second identity")
}
