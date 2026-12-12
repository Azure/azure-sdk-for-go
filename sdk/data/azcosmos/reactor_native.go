// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

//go:build cgo && ((darwin && !ios && arm64) || (linux && !android && (amd64 || arm64)))

package azcosmos

/*
#include <stdlib.h>
#include "azurecosmosdriver.h"
*/
import "C"

import (
	"runtime"
	"runtime/cgo"
	"sync"
	"unsafe"
)

// The driver is asynchronous: submitting an operation returns immediately and its result is posted
// to a completion queue, which the host drains. This is the reactor that does the draining.
//
// One goroutine per client blocks in cosmos_completion_queue_wait and hands each completion to the
// operation that submitted it, matched by the pointer-sized cookie the driver round-trips
// verbatim. Operations therefore block on a channel rather than on the queue, so many can be in
// flight against a single queue and none of them holds an OS thread.

// completionBatch is how many completions one wait call may drain. The queue hands back everything
// already available once it has woken, so a larger batch means fewer wait calls under load.
const completionBatch = 64

// completionWaitMillis bounds how long a wait call blocks before returning empty. The reactor only
// needs to wake to notice that it has been asked to stop, so this is a shutdown-latency knob
// rather than a throughput one.
const completionWaitMillis = 250

// calloc returns nil on allocation failure, unlike cgo's special malloc wrapper.
var allocateCompletionBatch = func() unsafe.Pointer {
	return C.calloc(C.size_t(completionBatch), C.size_t(C.sizeof_cosmos_completion_t))
}

// reactor drains one completion queue and delivers each completion to the operation that submitted
// it.
type reactor struct {
	queue *C.cosmos_completion_queue_t
	batch []C.cosmos_completion_t

	waitMillis uint32
	beforeWait func()

	// verbosity is the client's configured DiagnosticsVerbosity, applied to every completion this
	// reactor delivers. It is resolved once at construction rather than read from the client on
	// every completion, since a reactor is already one-per-client and the value never changes
	// after the client is built.
	verbosity DiagnosticsVerbosity

	// stop is closed to ask the loop to finish. done is closed by the loop when it has.
	stop chan struct{}
	done chan struct{}

	stopOnce sync.Once
}

// pendingOperation transfers exclusive completion ownership to one waiting caller or discard path.
//
// The channel is buffered so the reactor never blocks delivering a result, even if the submitting
// goroutine has already abandoned the wait because its context was cancelled.
type pendingOperation struct {
	result       chan completionResult
	delivered    chan struct{}
	deliveryOnce sync.Once
	mu           sync.Mutex
	closed       bool
}

func (p *pendingOperation) deliver(result completionResult) {
	p.mu.Lock()
	defer p.mu.Unlock()
	defer p.deliveryOnce.Do(func() {
		if p.delivered != nil {
			close(p.delivered)
		}
	})
	if p.closed {
		result.release()
		return
	}
	p.result <- result
}

// abandon marks the operation closed, so a deliver racing with it releases the result itself
// instead of blocking or leaking it, and atomically claims whatever result was already buffered at
// that moment. The second return value reports whether one was: a true result must not be
// discarded as part of cancellation, since the native operation can complete (successfully or not)
// in the same instant the caller's context is noticed as cancelled, and that outcome is the real
// one to report.
func (p *pendingOperation) abandon() (completionResult, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	select {
	case result := <-p.result:
		return result, true
	default:
		return completionResult{}, false
	}
}

// newReactor creates a completion queue on the runtime and starts draining it.
func newReactor(rt *C.cosmos_runtime_t, verbosity DiagnosticsVerbosity) (*reactor, error) {
	return newReactorWithWait(rt, completionWaitMillis, nil, verbosity)
}

// newReactorWithWait is newReactor with a configurable wait and observation hook for tests.
func newReactorWithWait(
	rt *C.cosmos_runtime_t,
	waitMillis uint32,
	beforeWait func(),
	verbosity DiagnosticsVerbosity,
) (*reactor, error) {
	options := C.cosmos_completion_queue_options_t{
		capacity_hint: C.uint32_t(completionBatch),
		max_capacity:  0, // unbounded; the driver's own backpressure applies
		// Rich error details are what let a failed operation report a message and headers rather
		// than a bare status.
		include_error_details: C.bool(true),
	}

	queue := C.cosmos_completion_queue_create(rt, &options)
	if queue == nil {
		return nil, &Error{
			Code:    CodeClientError,
			Message: "azcosmos: creating the completion queue",
		}
	}

	memory := allocateCompletionBatch()
	if memory == nil {
		C.cosmos_completion_queue_free(queue)
		return nil, &Error{
			Code:    CodeClientError,
			Message: "azcosmos: allocating the completion batch",
		}
	}

	r := &reactor{
		queue:      queue,
		batch:      unsafe.Slice((*C.cosmos_completion_t)(memory), completionBatch),
		waitMillis: waitMillis,
		beforeWait: beforeWait,
		verbosity:  verbosity,
		stop:       make(chan struct{}),
		done:       make(chan struct{}),
	}
	go r.run()
	return r, nil
}

// run drains the queue until stopped. It owns the C-allocated batch for its lifetime.
func (r *reactor) run() {
	defer close(r.done)
	defer C.free(unsafe.Pointer(&r.batch[0]))

	// The wait call blocks in C, which parks the calling thread. Pinning the goroutine to its own
	// OS thread keeps the Go scheduler from having to grow the thread pool around it, and keeps
	// the blocking call off a thread that other goroutines are sharing.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	batch := r.batch
	for {
		select {
		case <-r.stop:
			// Drain what is already queued before leaving, so operations that completed while
			// shutdown was starting still get their result rather than hanging.
			r.drainOnce(batch, 0)
			return
		default:
		}
		if r.beforeWait != nil {
			r.beforeWait()
		}
		r.drainOnce(batch, r.waitMillis)
	}
}

// drainOnce waits up to timeoutMillis for completions and delivers everything it receives.
func (r *reactor) drainOnce(batch []C.cosmos_completion_t, timeoutMillis uint32) {
	n := C.cosmos_completion_queue_wait(
		r.queue,
		&batch[0],
		C.uintptr_t(len(batch)),
		C.uint32_t(timeoutMillis),
	)
	if n == 0 {
		return
	}
	// Delivered records were moved and zeroed; only unclaimed slots still own native backing.
	defer C.cosmos_completion_queue_free_completions(&batch[0], n)

	for i := 0; i < int(n); i++ {
		r.deliver(&batch[i])
	}
}

// deliver hands one completion to the operation that submitted it.
//
// The cookie is a cgo.Handle for the pendingOperation. A completion whose cookie is zero or no
// longer valid is dropped: that means the submitting goroutine has already gone away, which is not
// an error, and dereferencing it would be a use-after-free. Those paths return before transfer,
// so the completion still owns anything it carries and the free at the end of the drain reclaims
// it.
func (r *reactor) deliver(completion *C.cosmos_completion_t) {
	cookie := uintptr(completion.user_data)
	if cookie == 0 {
		return
	}

	value, valid := cgoHandleValue(cgo.Handle(cookie))
	if !valid {
		return
	}
	pending, ok := value.(*pendingOperation)
	if !ok {
		return
	}

	// Clear the source before publishing: the caller can prepare and free its record immediately,
	// independently of batch cleanup and the next poll.
	pending.deliver(moveCompletion(completion, r.verbosity))
}

// close stops the reactor and releases the queue. It is idempotent.
//
// Shutting the queue down first unblocks its wait call and rejects new submissions; it does not
// cancel operations already in flight. Client.Close drains callers and pending native work first.
func (r *reactor) close() {
	if r == nil {
		return
	}
	r.stopOnce.Do(func() {
		close(r.stop)
		C.cosmos_completion_queue_shutdown(r.queue)
		<-r.done
		// Freed only after the loop has returned, so nothing can be waiting on it.
		C.cosmos_completion_queue_free(r.queue)
		r.queue = nil
		r.batch = nil
	})
}
