// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package blob

import (
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"sync"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/stretchr/testify/require"
)

// gzipEncodedBlobServer models a blob whose stored bytes are gzip-compressed and whose HTTP
// headers carry Content-Encoding: gzip. Like Azure Blob Storage, it slices the stored (compressed)
// bytes for x-ms-range and echoes the blob's Content-Encoding on the 206 response; it does not
// compress anything based on the request's Accept-Encoding.
type gzipEncodedBlobServer struct {
	stored []byte

	mu              sync.Mutex
	acceptEncodings []string
}

func (s *gzipEncodedBlobServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.acceptEncodings = append(s.acceptEncodings, r.Header.Get("Accept-Encoding"))
	s.mu.Unlock()

	rangeHeader := rawHeaderValue(r.Header, "x-ms-range")
	start, end := requestedRange(rangeHeader)
	if rangeHeader == "" {
		start, end = 0, int64(len(s.stored))-1
	}
	if start < 0 || end < start || end >= int64(len(s.stored)) {
		w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
		return
	}
	slice := s.stored[start : end+1]

	header := w.Header()
	header.Set("Content-Encoding", "gzip")
	header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(s.stored)))
	header.Set("Content-Length", strconv.Itoa(len(slice)))
	header.Set("ETag", `"0x8D0000000000001"`)
	header.Set("x-ms-blob-type", "BlockBlob")
	w.WriteHeader(http.StatusPartialContent)
	_, _ = w.Write(slice)
}

func (s *gzipEncodedBlobServer) seenAcceptEncodings() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.acceptEncodings...)
}

// gzipEncodedBlob returns the stored bytes of a gzip-encoded blob holding payload.
func gzipEncodedBlob(t *testing.T, payload []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, err := zw.Write(payload)
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

// newGzipEncodedBlobClient starts a server for stored and returns a client that uses Go's
// default http.Transport, where automatic gzip negotiation and decompression happen.
func newGzipEncodedBlobClient(t *testing.T, stored []byte) (*Client, *gzipEncodedBlobServer) {
	t.Helper()
	srv := &gzipEncodedBlobServer{stored: stored}
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)

	client, err := NewClientWithNoCredential(ts.URL+"/account/container/blob.gz", nil)
	require.NoError(t, err)
	return client, srv
}

func requireNoGzipNegotiation(t *testing.T, accepts []string) {
	t.Helper()
	require.NotEmpty(t, accepts, "the server should have received at least one request")
	for _, ae := range accepts {
		require.NotContains(t, ae, "gzip", "a ranged GET must not negotiate gzip with the transport")
	}
}

// Ranged reads of a Content-Encoding: gzip blob return the stored (compressed) bytes. The range
// policy moves the Range header to x-ms-range, and the request then reaches http.Transport with
// no Range header. Without an explicit Accept-Encoding, the transport adds Accept-Encoding: gzip
// and transparently gunzips the stored byte slice it gets back, which returns the wrong bytes and
// strips Content-Encoding and Content-Length from the response.
func TestDownloadStreamRangeWithContentEncodingGzip(t *testing.T) {
	payload := bytes.Repeat([]byte("azblob ranged download payload\n"), 16)
	stored := gzipEncodedBlob(t, payload)

	for _, tt := range []struct {
		name   string
		offset int64
		count  int64
	}{
		{"FromStart", 0, int64(len(stored))},
		{"MidStream", 8, int64(len(stored) - 16)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			client, srv := newGzipEncodedBlobClient(t, stored)

			resp, err := client.DownloadStream(context.Background(), &DownloadStreamOptions{
				Range: HTTPRange{Offset: tt.offset, Count: tt.count},
			})
			require.NoError(t, err)

			// The response carries the blob's stored headers and the stored bytes.
			require.NotNil(t, resp.ContentEncoding, "Content-Encoding must not be stripped")
			require.Equal(t, "gzip", *resp.ContentEncoding)
			require.NotNil(t, resp.ContentLength, "Content-Length must not be stripped")
			require.Equal(t, tt.count, *resp.ContentLength)

			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			require.NoError(t, resp.Body.Close())
			require.Equal(t, stored[tt.offset:tt.offset+tt.count], body)
			requireNoGzipNegotiation(t, srv.seenAcceptEncodings())
		})
	}
}

// DownloadBuffer and DownloadFile of a Content-Encoding: gzip blob must deliver the stored bytes
// unchanged. Every block read is a ranged GET, so each of them used to be transparently gunzipped
// by http.Transport: the block copy failed or the download panicked on the stripped Content-Length.
func TestDownloadBufferAndFileWithContentEncodingGzip(t *testing.T) {
	payload := bytes.Repeat([]byte("azblob ranged download payload\n"), 16)
	stored := gzipEncodedBlob(t, payload)
	// Several blocks, so the parallel download reads ranges that are slices of a gzip stream
	// rather than gzip streams of their own.
	blockSize := int64(len(stored) / 3)
	require.Greater(t, blockSize, int64(1))

	t.Run("DownloadBuffer", func(t *testing.T) {
		client, srv := newGzipEncodedBlobClient(t, stored)
		buf := make([]byte, len(stored))

		n, err := client.DownloadBuffer(context.Background(), buf, &DownloadBufferOptions{
			Range:     HTTPRange{Offset: 0, Count: int64(len(stored))},
			BlockSize: blockSize,
		})
		require.NoError(t, err)
		require.Equal(t, int64(len(stored)), n)
		require.Equal(t, stored, buf)
		requireNoGzipNegotiation(t, srv.seenAcceptEncodings())
	})

	t.Run("DownloadFile", func(t *testing.T) {
		client, srv := newGzipEncodedBlobClient(t, stored)
		file, err := os.CreateTemp(t.TempDir(), "download")
		require.NoError(t, err)
		defer func() { require.NoError(t, file.Close()) }()

		n, err := client.DownloadFile(context.Background(), file, &DownloadFileOptions{BlockSize: blockSize})
		require.NoError(t, err)
		require.Equal(t, int64(len(stored)), n)

		got, err := os.ReadFile(file.Name())
		require.NoError(t, err)
		require.Equal(t, stored, got)
		requireNoGzipNegotiation(t, srv.seenAcceptEncodings())
	})
}

// noContentLengthTransport answers ranged GETs with 206 Partial Content and a Content-Range, but
// without a Content-Length header. That is what the client sees whenever the response body was
// transparently decoded by a transport (or a proxy) and the framing length was dropped.
type noContentLengthTransport struct {
	data []byte
}

func (t *noContentLengthTransport) Do(req *http.Request) (*http.Response, error) {
	start, end := requestedRange(rawHeaderValue(req.Header, "x-ms-range"))
	if end >= int64(len(t.data)) {
		end = int64(len(t.data)) - 1
	}
	header := http.Header{}
	header.Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(t.data)))
	header.Set("ETag", `"etag"`)
	return &http.Response{
		Request:       req,
		StatusCode:    http.StatusPartialContent,
		Status:        fmt.Sprintf("%d %s", http.StatusPartialContent, http.StatusText(http.StatusPartialContent)),
		Header:        header,
		Body:          io.NopCloser(bytes.NewReader(t.data[start : end+1])),
		ContentLength: -1,
	}, nil
}

// A ranged chunk response without Content-Length must not be dereferenced as a nil *int64 in
// the parallel download paths. The chunk reports the number of bytes actually written instead.
func TestDownloadBufferRangeWithoutContentLength(t *testing.T) {
	data := bytes.Repeat([]byte("data"), 300)

	client, err := NewClientWithNoCredential("https://fake.blob.core.windows.net/container/blob", &ClientOptions{
		ClientOptions: policy.ClientOptions{Transport: &noContentLengthTransport{data: data}},
	})
	require.NoError(t, err)

	buf := make([]byte, len(data))
	n, err := client.DownloadBuffer(context.Background(), buf, &DownloadBufferOptions{
		Range:     HTTPRange{Offset: 0, Count: int64(len(data))},
		BlockSize: 200,
	})
	require.NoError(t, err)
	require.Equal(t, int64(len(data)), n)
	require.Equal(t, data, buf)
}
