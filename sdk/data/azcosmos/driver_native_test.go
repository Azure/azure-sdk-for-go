// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && ((darwin && !ios && arm64) || (linux && !android && amd64))

package azcosmos

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/stretchr/testify/require"
)

// emulatorKey is the Cosmos DB emulator's well-known account key, which is published in the
// emulator documentation and grants nothing anywhere else.
const emulatorKey = "C2y6yDjf5/R+ob0N8A7Cgv30VRDJIWEHLM+4QDU5DE2nQ9nDuVTqobD4b8mGGyPMbIZnqyMsEcaGQy67XIw/Jw=="

func TestVerifyDriverVersion(t *testing.T) {
	require.NoError(t, verifyDriverVersion())
}

func TestNativeFaultInjectionOptionsBuild(t *testing.T) {
	d := &nativeDriver{faultRules: []nativeFaultRule{{
		id: "throttle-read", kind: nativeFaultOperationReadItem,
		errorType: nativeFaultErrorTooManyRequests, hitLimit: to(int64(2)),
		retryAfter: to(time.Millisecond),
	}}}
	require.NoError(t, d.buildRuntime())
	require.NoError(t, d.buildAccount(driverConfig{
		endpoint: "https://myaccount.documents.azure.com", accountKey: emulatorKey,
	}))
	t.Cleanup(func() { require.NoError(t, d.close()) })
	options, err := d.buildDriverOptions()
	require.NoError(t, err)
	require.NotNil(t, options)
	freeNativeDriverOptions(options)
}

// The emulator exposes only one gateway path, so transport selection is verified at the ABI
// mapping boundary while region and container selection are covered behaviorally.
func TestNativeFaultRuleMapsTransportResultAndLifecycle(t *testing.T) {
	rule := nativeFaultRule{
		id:               "availability-rule",
		kind:             nativeFaultOperationReadItem,
		region:           "East US",
		containerID:      "items",
		transportKind:    nativeFaultTransportGatewayV2,
		customStatusCode: to(int32(http.StatusServiceUnavailable)),
		customSubStatus:  to(int32(0)),
		hitLimit:         to(int64(0)),
		delay:            to(time.Duration(0)),
		retryAfter:       to(time.Duration(0)),
		startDelay:       to(time.Duration(0)),
		expireAfter:      to(time.Duration(0)),
	}

	mapped := inspectNativeFaultRule(rule)
	require.Equal(t, "availability-rule", mapped.id)
	require.Equal(t, nativeFaultOperationReadItem, mapped.kind)
	require.Equal(t, "East US", mapped.region)
	require.Equal(t, "items", mapped.containerID)
	require.Equal(t, nativeFaultTransportGatewayV2, mapped.transportKind)
	require.Zero(t, mapped.errorType)
	require.Zero(t, mapped.hitLimit)
	require.Zero(t, mapped.delayMS)
	require.Equal(t, float32(1), mapped.probability)
	require.Equal(t, int32(http.StatusServiceUnavailable), mapped.customStatusCode)
	require.Zero(t, mapped.customSubStatus)
	require.Zero(t, mapped.retryAfterMS)
	require.Zero(t, mapped.startDelayMS)
	require.Zero(t, mapped.expireAfterMS)
}

func TestNativeFaultRulePreservesThrottleResponseDefaults(t *testing.T) {
	mapped := inspectNativeFaultRule(nativeFaultRule{
		errorType:  nativeFaultErrorTooManyRequests,
		retryAfter: to(time.Millisecond),
	})

	require.Equal(t, int32(http.StatusTooManyRequests), mapped.customStatusCode)
	require.Equal(t, nativeFaultThrottleSubStatus, mapped.customSubStatus)
	require.Equal(t, int64(1), mapped.retryAfterMS)
}

func TestNativeFaultRulePreservesUnsetSentinels(t *testing.T) {
	mapped := inspectNativeFaultRule(nativeFaultRule{})

	require.Equal(t, int64(-1), mapped.hitLimit)
	require.Equal(t, int64(-1), mapped.delayMS)
	require.Zero(t, mapped.customStatusCode)
	require.Equal(t, int32(-1), mapped.customSubStatus)
	require.Equal(t, int64(-1), mapped.retryAfterMS)
	require.Equal(t, int64(-1), mapped.startDelayMS)
	require.Equal(t, int64(-1), mapped.expireAfterMS)
}

func TestValidateDriverVersions(t *testing.T) {
	for _, tt := range []struct {
		name   string
		header string
		linked string
	}{
		{"matching", expectedNativeDriverVersion, expectedNativeDriverVersion},
		{"header mismatch", "different-header", expectedNativeDriverVersion},
		{"library mismatch", expectedNativeDriverVersion, "different-library"},
		{"matching wrong version", "different-version", "different-version"},
		{"all different", "different-header", "different-library"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validateDriverVersions(tt.header, tt.linked)
			if tt.name == "matching" {
				require.NoError(t, err)
				return
			}
			var cosmosErr *Error
			require.ErrorAs(t, err, &cosmosErr)
			require.Equal(t, CodeClientError, cosmosErr.Code)
			require.False(t, cosmosErr.FromWire)
			require.Contains(t, cosmosErr.Message, fmt.Sprintf("vendored header %q", tt.header))
			require.Contains(t, cosmosErr.Message, fmt.Sprintf("linked library %q", tt.linked))
			require.Contains(t, cosmosErr.Message, fmt.Sprintf("Go pin %q", expectedNativeDriverVersion))
		})
	}
}

// The runtime and the account reference are built without contacting the service, so this covers
// acquiring and releasing them anywhere. Creating the driver is what needs a reachable account;
// see TestNativeDriverCreationContactsTheAccount.
func TestNativeRuntimeAndAccountLifecycle(t *testing.T) {
	d := &nativeDriver{}
	require.NoError(t, d.buildRuntime())
	require.NotNil(t, d.runtime)

	require.NoError(t, d.buildAccount(driverConfig{
		endpoint:   "https://myaccount.documents.azure.com",
		accountKey: emulatorKey,
	}))
	require.NotNil(t, d.account)

	require.NoError(t, d.close())
	require.Nil(t, d.runtime, "close must not leave a dangling handle")
	require.Nil(t, d.account)
	require.NoError(t, d.close(), "close is idempotent")
}

// ApplicationID is passed unchanged to the driver, which owns validation.
// The C ABI reports only an invalid-option status, so the binding names both possible sources.
func TestNativeRuntimeRejectsInvalidApplicationID(t *testing.T) {
	for _, applicationID := range []string{
		"order-service/1.2.3",
		"order service",
		"abcdefghijklmnopqrstuvwxyz",
	} {
		t.Run(applicationID, func(t *testing.T) {
			runtime, err := NewRuntime(&RuntimeOptions{ApplicationID: applicationID})

			var cosmosErr *Error
			require.ErrorAs(t, err, &cosmosErr)
			require.Equal(t, CodeClientError, cosmosErr.Code)
			require.Equal(t, nativeInvalidOptionSubStatus(), cosmosErr.SubStatus)
			require.Contains(t, cosmosErr.Message, "ApplicationID")
			require.NotContains(t, cosmosErr.Message, applicationID, "do not echo telemetry identifiers")
			require.Nil(t, runtime)
		})
	}
}

// Repeated cycles catch a handle that close forgets to release, which a single cycle would not.
func TestNativeLifecycleIsRepeatable(t *testing.T) {
	for range 20 {
		d := &nativeDriver{}
		require.NoError(t, d.buildRuntime())
		require.NoError(t, d.buildAccount(driverConfig{
			endpoint:   "https://myaccount.documents.azure.com",
			accountKey: emulatorKey,
		}))
		require.NoError(t, d.close())
	}
}

// The endpoint is validated by the driver when the account reference is built, before any
// credential is sent. It classifies as a client error rather than a bad request: no service was
// contacted, so there is nothing to blame the service for.
func TestNativeAccountRejectsMalformedEndpoint(t *testing.T) {
	d := &nativeDriver{}
	require.NoError(t, d.buildRuntime())
	t.Cleanup(func() { _ = d.close() })

	err := d.buildAccount(driverConfig{endpoint: "not-a-url", accountKey: emulatorKey})
	require.Error(t, err)

	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientError, cosmosErr.Code)
	require.False(t, cosmosErr.FromWire)
	// The driver's own description has to survive translation, or the caller is left with a
	// status and no way to tell which of the inputs was wrong.
	require.Contains(t, cosmosErr.Message, "building the account reference")
	require.Contains(t, cosmosErr.Message, "account endpoint URL")
}

func TestNativeTokenCredentialAccepted(t *testing.T) {
	client, err := newTestTokenClient("https://myaccount.documents.azure.com", fakeTokenCredential{}, nil)
	require.NoError(t, err)
	require.NoError(t, client.Close())
}

func TestOpenDriverReleasesConfigurationCredentialReferences(t *testing.T) {
	d, err := openDriver(driverConfig{
		endpoint:   "https://myaccount.documents.azure.com",
		accountKey: emulatorKey,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, d.close()) })

	require.Empty(t, d.cfg.accountKey)
	require.Nil(t, d.cfg.tokenCredential)
}

type blockingTokenCredential struct {
	started     chan struct{}
	stopped     chan struct{}
	startedOnce sync.Once
	stoppedOnce sync.Once
}

type gatedFailingTokenCredential struct {
	attempts atomic.Int32
	started  chan struct{}
	release  chan struct{}
	once     sync.Once
}

func (c *gatedFailingTokenCredential) GetToken(
	_ context.Context,
	_ policy.TokenRequestOptions,
) (azcore.AccessToken, error) {
	c.attempts.Add(1)
	c.once.Do(func() { close(c.started) })
	<-c.release
	return azcore.AccessToken{}, errors.New("temporary token failure")
}

func (c *blockingTokenCredential) GetToken(
	ctx context.Context,
	_ policy.TokenRequestOptions,
) (azcore.AccessToken, error) {
	c.startedOnce.Do(func() { close(c.started) })
	<-ctx.Done()
	c.stoppedOnce.Do(func() { close(c.stopped) })
	return azcore.AccessToken{}, ctx.Err()
}

// Closing a client must not cancel credentials still retained by a shared native cache.
func TestCloseWaitsForTokenAcquisition(t *testing.T) {
	credential := &gatedFailingTokenCredential{
		started: make(chan struct{}), release: make(chan struct{}),
	}
	client, err := newTestTokenClient("https://myaccount.documents.azure.com", credential, nil)
	require.NoError(t, err)

	initialized := make(chan error, 1)
	go func() { initialized <- client.initialize(context.Background()) }()
	<-credential.started

	closed := make(chan error, 1)
	go func() { closed <- client.Close() }()

	select {
	case <-closed:
		t.Fatal("Close returned before token acquisition completed")
	case <-time.After(20 * time.Millisecond):
	}
	close(credential.release)
	select {
	case err := <-initialized:
		var cosmosErr *Error
		require.ErrorAs(t, err, &cosmosErr)
		require.Equal(t, CodeAuthenticationFailed, cosmosErr.Code)
	case <-time.After(time.Second):
		t.Fatal("Initialize did not return after token acquisition completed")
	}
	select {
	case err := <-closed:
		require.NoError(t, err)
	case <-time.After(time.Second):
		t.Fatal("Close did not return after token acquisition completed")
	}
}

// The token callback proves driver creation was submitted. Cancellation ends only the Go wait.
func TestNativeCancellationAfterSubmission(t *testing.T) {
	credential := &blockingTokenCredential{
		started: make(chan struct{}),
		stopped: make(chan struct{}),
	}
	client, err := newTestTokenClient("https://myaccount.documents.azure.com", credential, nil)
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())
	initialized := make(chan error, 1)
	go func() { initialized <- client.initialize(ctx) }()
	<-credential.started
	cancel()

	select {
	case err := <-initialized:
		require.ErrorIs(t, err, context.Canceled)
		var cosmosErr *Error
		require.ErrorAs(t, err, &cosmosErr)
		require.Equal(t, CodeOperationCancelled, cosmosErr.Code)
	case <-time.After(time.Second):
		t.Fatal("Initialize did not stop waiting after context cancellation")
	}

	select {
	case <-credential.stopped:
		t.Fatal("caller cancellation must not cancel the client-wide credential")
	default:
	}
	// This test credential must be explicitly released; client closure does not cancel it.
	client.driver.tokenProvider.cancel()
	require.NoError(t, client.Close())
	select {
	case <-credential.stopped:
	case <-time.After(time.Second):
		t.Fatal("Close did not stop the deliberately blocked token acquisition")
	}

}

func TestCloseDrainsNativeWorkAfterCallerCancellation(t *testing.T) {
	credential := &gatedFailingTokenCredential{
		started: make(chan struct{}), release: make(chan struct{}),
	}
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(credential.release) }) }
	client, err := newTestTokenClient("https://myaccount.documents.azure.com", credential, nil)
	require.NoError(t, err)
	t.Cleanup(func() { unblock(); require.NoError(t, client.Close()) })
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- client.initialize(ctx) }()
	<-credential.started
	cancel()
	select {
	case err := <-result:
		require.ErrorIs(t, err, context.Canceled)
	case <-time.After(time.Second):
		t.Fatal("caller cancellation did not return")
	}
	closed := make(chan error, 1)
	go func() { closed <- client.Close() }()
	select {
	case <-closed:
		t.Fatal("Close released native resources while credential work was still in flight")
	case <-time.After(50 * time.Millisecond):
	}
	unblock()
	select {
	case err := <-closed:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Close failed to drain the terminal completion")
	}
}

// Callers already waiting on one failed attempt all receive that result. Only a caller arriving
// after it finishes may start a retry.
func TestConcurrentCallersShareFailedInitialization(t *testing.T) {
	credential := &gatedFailingTokenCredential{
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	client, err := newTestTokenClient("https://myaccount.documents.azure.com", credential, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })

	const callers = 8
	waiting := make(chan struct{}, callers-1)
	client.driver.beforeCreationWait = func() { waiting <- struct{}{} }
	results := make(chan error, callers)

	// Start the leader first and wait until its token request proves native initialization is in
	// flight before releasing the remaining callers.
	go func() { results <- client.initialize(context.Background()) }()
	<-credential.started
	for range callers - 1 {
		go func() {
			results <- client.initialize(context.Background())
		}()
	}
	for range callers - 1 {
		<-waiting
	}
	close(credential.release)

	var first error
	var firstCosmosErr *Error
	for range callers {
		err := <-results
		require.Error(t, err)
		if first == nil {
			first = err
			require.ErrorAs(t, first, &firstCosmosErr)
		} else {
			require.EqualError(t, err, first.Error())
			var cosmosErr *Error
			require.ErrorAs(t, err, &cosmosErr)
			require.NotSame(t, firstCosmosErr, cosmosErr)
		}
	}
	require.Equal(t, int32(2), credential.attempts.Load(),
		"Rust retries twice inside one shared initialization attempt")
}

// When the leader and follower contexts finish together, the follower observes its own cause
// regardless of which ready select branch wins.
func TestInitializationWaiterReturnsOwnCancellationCause(t *testing.T) {
	done := make(chan struct{})
	close(done)
	d := &nativeDriver{
		creating: &driverCreation{
			done: done,
			err:  context.DeadlineExceeded,
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	for range 100 {
		_, err := d.ensureDriver(ctx)
		require.ErrorIs(t, err, context.Canceled)
		require.NotErrorIs(t, err, context.DeadlineExceeded)
	}
}

// Initialize creates the driver and fills the account-properties and routing caches. The cached
// handle proves a later operation will not initialize again.
func TestNativeInitializeCreatesTheDriver(t *testing.T) {
	endpoint, _, _ := emulatorConfiguration(t)

	cred, err := NewKeyCredential(emulatorKey)
	require.NoError(t, err)

	client, err := newTestClientWithKey(endpoint, cred, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	require.NoError(t, client.initialize(t.Context()))
	driver, err := client.driver.ensureDriver(context.Background())
	require.NoError(t, err)
	require.NotNil(t, driver)

	// The result is cached, so a second call neither refetches nor returns a different handle.
	again, err := client.driver.ensureDriver(context.Background())
	require.NoError(t, err)
	require.Equal(t, driver, again)
}

// Construction is local, so an unreachable account does not make it fail.
func TestNativeConstructionDoesNotContactTheAccount(t *testing.T) {
	cred, err := NewKeyCredential(emulatorKey)
	require.NoError(t, err)

	// Port 1 is reserved and never listening, so reaching it would fail rather than hang.
	client, err := newTestClientWithKey("https://127.0.0.1:1", cred, nil)
	require.NoError(t, err)
	require.NoError(t, client.Close())
}

// A closed driver has to report that rather than hand back a NULL handle, which the C ABI would
// reject with a confusing null-argument error at best and dereference at worst.
func TestNativeEnsureDriverAfterCloseIsRejected(t *testing.T) {
	cred, err := NewKeyCredential(emulatorKey)
	require.NoError(t, err)

	client, err := newClient("https://myaccount.documents.azure.com", cred.key(), nil, nil)
	require.NoError(t, err)

	// Captured before Close, which drops the client's reference to it.
	d := client.driver
	require.NoError(t, client.Close())

	driver, err := d.ensureDriver(context.Background())
	require.Nil(t, driver, "a closed client must not yield a handle")
	require.Error(t, err)

	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeClientClosed, cosmosErr.Code)
}

// An unreachable account has to report that the transport failed rather than that the service was
// unavailable. The driver pairs transport failures with a synthetic 503, so classifying on the
// status alone would blame the service for a local failure.
func TestNativeUnreachableAccountReportsTransportFailure(t *testing.T) {
	cred, err := NewKeyCredential(emulatorKey)
	require.NoError(t, err)

	client, err := newClient("https://127.0.0.1:1", cred.key(), nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	_, err = client.driver.ensureDriver(context.Background())
	require.Error(t, err)

	var cosmosErr *Error
	require.ErrorAs(t, err, &cosmosErr)
	require.Equal(t, CodeTransportFailure, cosmosErr.Code)
	require.False(t, cosmosErr.FromWire, "no service responded")

	client.driver.mu.Lock()
	require.False(t, client.driver.created, "failed initialization must remain retryable")
	client.driver.mu.Unlock()

	// A later call makes a fresh attempt rather than returning a cached error.
	_, again := client.driver.ensureDriver(context.Background())
	require.Error(t, again)
}

// localBlackholeEndpoint accepts connections without completing TLS, so initialization stalls
// deterministically until its context expires.
func localBlackholeEndpoint(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	var (
		mu          sync.Mutex
		connections []net.Conn
	)
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			connections = append(connections, connection)
			mu.Unlock()
		}
	}()

	t.Cleanup(func() {
		require.NoError(t, listener.Close())
		<-acceptDone
		mu.Lock()
		defer mu.Unlock()
		for _, connection := range connections {
			require.NoError(t, connection.Close())
		}
	})

	return "https://" + listener.Addr().String()
}

// Creating the driver reads the account's properties, so it does network I/O and has to honor the
// caller's context. It is submitted to the completion queue rather than run through the driver's
// blocking constructor precisely so that it can: against an endpoint that never answers, the
// blocking constructor returns only after the driver's own transport timeout, measured at over
// fifteen seconds, no matter what deadline the caller set.
func TestNativeDriverCreationHonorsContext(t *testing.T) {
	cred, err := NewKeyCredential(emulatorKey)
	require.NoError(t, err)

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	client, err := newTestClientWithKey(localBlackholeEndpoint(t), cred, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	start := time.Now()
	err = client.initialize(ctx)
	elapsed := time.Since(start)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	// Generously above the deadline and far below the transport timeout, so this fails if the
	// blocking constructor comes back rather than on a slow machine.
	require.Less(t, elapsed, 5*time.Second,
		"the deadline was not honored; creation ran to the driver's own timeout instead")
}

// An explicit end-to-end timeout starts before lazy driver creation, not after initialization and
// container resolution have already consumed their own unbounded time.
func TestNativeEndToEndTimeoutBoundsLazyInitialization(t *testing.T) {
	cred, err := NewKeyCredential(emulatorKey)
	require.NoError(t, err)
	client, err := newTestClientWithKey(localBlackholeEndpoint(t), cred, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	container := localTestContainer(client, "db", "items")

	start := time.Now()
	_, err = container.ReadItem(
		context.Background(),
		NewPartitionKeyString("pk"),
		"item-1",
		&ReadItemOptions{Operation: OperationOptions{EndToEndTimeout: to(time.Duration(200 * time.Millisecond))}},
	)
	elapsed := time.Since(start)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, elapsed, 5*time.Second,
		"the explicit budget started after lazy initialization instead of at operation entry")
}

// A context that expired must leave initialization retryable.
func TestNativeCancelledDriverCreationIsNotRemembered(t *testing.T) {
	cred, err := NewKeyCredential(emulatorKey)
	require.NoError(t, err)

	client, err := newClient(localBlackholeEndpoint(t), cred.key(), nil, nil)
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	_, err = client.driver.ensureDriver(ctx)
	require.ErrorIs(t, err, context.DeadlineExceeded)

	client.driver.mu.Lock()
	defer client.driver.mu.Unlock()
	require.False(t, client.driver.created, "a cancelled attempt reached no verdict")
	require.Nil(t, client.driver.creating, "the attempt is over")
}

func TestPreCancelledInitializeDoesNotSubmit(t *testing.T) {
	credential := &blockingTokenCredential{
		started: make(chan struct{}),
		stopped: make(chan struct{}),
	}
	client, err := newTestTokenClient("https://myaccount.documents.azure.com", credential, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, client.Close()) })

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	require.ErrorIs(t, client.initialize(ctx), context.Canceled)

	select {
	case <-credential.started:
		t.Fatal("pre-cancelled Initialize submitted native driver creation")
	default:
	}
}

func TestAwaitCompletionDoesNotSubmitAfterCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	submitted, err := (&nativeDriver{}).inspectAwaitCompletionSubmission(ctx)

	require.ErrorIs(t, err, context.Canceled)
	require.False(t, submitted)
}

// TestOpenDriverPropagatesClientOptionsDiagnosticsVerbosity walks every DiagnosticsVerbosity
// constant, verifying it reaches the client's reactor unchanged. openDriver does none of its own
// network I/O, so this exercises the whole path from ClientOptions through driverConfig to the
// reactor without needing a live account.
func TestOpenDriverPropagatesClientOptionsDiagnosticsVerbosity(t *testing.T) {
	for _, verbosity := range []DiagnosticsVerbosity{
		DiagnosticsVerbosityDefault,
		DiagnosticsVerbositySummary,
		DiagnosticsVerbosityDetailed,
	} {
		t.Run(verbosity.String(), func(t *testing.T) {
			client, err := newClient(
				"https://myaccount.documents.azure.com",
				testAccountKey,
				nil,
				&ClientOptions{DiagnosticsVerbosity: verbosity},
			)
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, client.Close()) })

			require.Equal(t, verbosity, client.driver.reactor.verbosity)
		})
	}
}
