// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package shared

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGetURLs(t *testing.T) {
	for _, tc := range []struct {
		in, blob, dfs string
	}{
		{"https://acct.dfs.core.windows.net/fs/dir/file", "https://acct.blob.core.windows.net/fs/dir/file", "https://acct.dfs.core.windows.net/fs/dir/file"},
		{"https://acct.blob.core.windows.net/fs/dir/file", "https://acct.blob.core.windows.net/fs/dir/file", "https://acct.dfs.core.windows.net/fs/dir/file"},
		// ".blob." and ".dfs." in the path must not be rewritten
		{"https://acct.dfs.core.windows.net/fs/report.blob.txt", "https://acct.blob.core.windows.net/fs/report.blob.txt", "https://acct.dfs.core.windows.net/fs/report.blob.txt"},
		{"https://acct.blob.core.windows.net/fs/backup.dfs.tar?sv=x", "https://acct.blob.core.windows.net/fs/backup.dfs.tar?sv=x", "https://acct.dfs.core.windows.net/fs/backup.dfs.tar?sv=x"},
		{"http://127.0.0.1:10000/devstoreaccount1/fs/a.dfs.b", "http://127.0.0.1:10000/devstoreaccount1/fs/a.dfs.b", "http://127.0.0.1:10000/devstoreaccount1/fs/a.dfs.b"},
		{"https://acct.dfs.core.windows.net", "https://acct.blob.core.windows.net", "https://acct.dfs.core.windows.net"},
	} {
		blobURL, dfsURL := GetURLs(tc.in)
		require.Equal(t, tc.blob, blobURL, tc.in)
		require.Equal(t, tc.dfs, dfsURL, tc.in)
	}
}
