// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package file

import (
	"bytes"
	"context"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// fakeChunkWriter records appends and the flush position without a server.
type fakeChunkWriter struct {
	mu            sync.Mutex
	appendedBytes int64
	appendCalls   int
	flushPosition int64
	flushed       bool
}

func (f *fakeChunkWriter) AppendData(_ context.Context, _ int64, body io.ReadSeekCloser, _ *AppendDataOptions) (AppendDataResponse, error) {
	// Yield so concurrent upload goroutines overlap.
	time.Sleep(time.Millisecond)
	n, err := io.Copy(io.Discard, body)
	if err != nil {
		return AppendDataResponse{}, err
	}
	f.mu.Lock()
	f.appendedBytes += n
	f.appendCalls++
	f.mu.Unlock()
	return AppendDataResponse{}, nil
}

func (f *fakeChunkWriter) FlushData(_ context.Context, position int64, _ *FlushDataOptions) (FlushDataResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.flushPosition = position
	f.flushed = true
	return FlushDataResponse{}, nil
}

// bytePool is a plain []byte bufferManager for hermetic tests.
type bytePool struct {
	buffers chan []byte
	count   int
	max     int
	size    int64
}

func newBytePool(maxBuffers int, bufferSize int64) bufferManager[[]byte] {
	return &bytePool{buffers: make(chan []byte, maxBuffers), max: maxBuffers, size: bufferSize}
}

func (p *bytePool) Acquire() <-chan []byte { return p.buffers }

func (p *bytePool) Grow() (int, error) {
	if p.count < p.max {
		p.buffers <- make([]byte, p.size)
		p.count++
	}
	return p.count, nil
}

func (p *bytePool) Release(buffer []byte) { p.buffers <- buffer }

func (p *bytePool) Free() {
	for i := 0; i < p.count; i++ {
		<-p.buffers
	}
	p.count = 0
}

// TestCopyFromReaderConcurrentFlushPosition uploads many chunks with
// Concurrency > 1. Run with -race: the flush position must be accumulated
// without a data race and must equal the total bytes appended.
func TestCopyFromReaderConcurrentFlushPosition(t *testing.T) {
	// setDefaults clamps ChunkSize to at least 1 MiB, so the content must
	// span several MiB for multiple chunks to upload concurrently.
	const chunkSize = 1024 * 1024
	content := bytes.Repeat([]byte("a"), chunkSize*8+123)

	for i := 0; i < 5; i++ {
		dst := &fakeChunkWriter{}
		err := copyFromReader(context.Background(), bytes.NewReader(content), dst,
			UploadStreamOptions{ChunkSize: chunkSize, Concurrency: 8}, newBytePool)
		require.NoError(t, err)
		require.True(t, dst.flushed)
		require.Equal(t, int64(len(content)), dst.appendedBytes)
		require.Equal(t, int64(len(content)), dst.flushPosition)
		require.Equal(t, 9, dst.appendCalls)
	}
}
