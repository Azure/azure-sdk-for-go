// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azadmin_test

import (
	"context"
	"crypto/tls"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/runtime"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/internal/mock"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azadmin/backup"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azadmin/ekm"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azadmin/rbac"
	"github.com/Azure/azure-sdk-for-go/sdk/security/keyvault/azadmin/settings"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type popCredential struct{ t *testing.T }

func (c popCredential) GetToken(_ context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
	require.True(c.t, tro.EnableMTLSPoP, "Managed HSM must signal PoP without a client enable flag")
	return azcore.AccessToken{Token: "bearer", ExpiresOn: time.Now().Add(time.Hour)}, nil
}

func TestClientsSignalMTLSPoP(t *testing.T) {
	for _, name := range []string{"backup", "ekm", "rbac", "settings"} {
		t.Run(name, func(t *testing.T) {
			srv, close := mock.NewTLSServer()
			defer close()
			endpoint := srv.URL()
			srv.AppendResponse(mock.WithStatusCode(http.StatusUnauthorized),
				mock.WithHeader("WWW-Authenticate", `Bearer authorization="https://login.microsoftonline.com/tenant", resource="https://managedhsm.azure.net"`))
			if name == "backup" {
				srv.AppendResponse(mock.WithStatusCode(http.StatusAccepted),
					mock.WithHeader("Azure-AsyncOperation", endpoint+"/backup/status/job"),
					mock.WithBody([]byte(`{"status":"InProgress"}`)))
			} else {
				srv.AppendResponse(mock.WithBody([]byte(`{}`)))
			}
			// the clients signal PoP only through a transport that can present a client certificate
			options := azcore.ClientOptions{Transport: &http.Client{Transport: runtime.NewTokenBindingTransport(&runtime.TokenBindingTransportOptions{
				TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
			})}}
			switch name {
			case "backup":
				client, err := backup.NewClient(endpoint, popCredential{t}, &backup.ClientOptions{ClientOptions: options, DisableChallengeResourceVerification: true})
				require.NoError(t, err)
				_, err = client.BeginFullBackup(context.Background(), backup.SASTokenParameters{}, nil)
				require.NoError(t, err)
			case "ekm":
				client, err := ekm.NewClient(endpoint, popCredential{t}, &ekm.ClientOptions{ClientOptions: options, DisableChallengeResourceVerification: true})
				require.NoError(t, err)
				_, err = client.GetConnection(context.Background(), nil)
				require.NoError(t, err)
			case "rbac":
				client, err := rbac.NewClient(endpoint, popCredential{t}, &rbac.ClientOptions{ClientOptions: options, DisableChallengeResourceVerification: true})
				require.NoError(t, err)
				_, err = client.GetRoleDefinition(context.Background(), rbac.RoleScopeGlobal, "role", nil)
				require.NoError(t, err)
			case "settings":
				client, err := settings.NewClient(endpoint, popCredential{t}, &settings.ClientOptions{ClientOptions: options, DisableChallengeResourceVerification: true})
				require.NoError(t, err)
				_, err = client.GetSettings(context.Background(), nil)
				require.NoError(t, err)
			}
		})
	}
}

type backupCredentialFunc func(context.Context, policy.TokenRequestOptions) (azcore.AccessToken, error)

func (c backupCredentialFunc) GetToken(ctx context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
	return c(ctx, tro)
}

func TestBackupPollUsesHSMBinding(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewUnstartedServer(nil)
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		n := calls.Add(1)
		if n == 1 {
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Empty(t, body)
			assert.Empty(t, r.Header.Values("Authorization"))
			assert.Empty(t, r.TLS.PeerCertificates)
			w.Header().Set("WWW-Authenticate", `Bearer authorization="https://login.example/hsm-tenant", resource="https://managedhsm.azure.net"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		assert.Equal(t, "mtls_pop fixture", r.Header.Get("Authorization"))
		assert.Equal(t, []string{"true"}, r.Header.Values("x-ms-tokenboundauth"))
		if assert.Len(t, r.TLS.PeerCertificates, 1) {
			assert.Equal(t, server.TLS.Certificates[0].Certificate[0], r.TLS.PeerCertificates[0].Raw)
		}
		w.Header().Set("Content-Type", "application/json")
		switch n {
		case 2:
			assert.Equal(t, http.MethodPost, r.Method)
			assert.Equal(t, "/backup", r.URL.Path)
			assert.JSONEq(t, `{"storageResourceUri":"https://storage.example/backup","useManagedIdentity":true}`, string(body))
			w.Header().Set("Azure-AsyncOperation", server.URL+"/backup/status/job")
			w.WriteHeader(http.StatusAccepted)
			_, _ = io.WriteString(w, `{"status":"InProgress"}`)
		case 3:
			assert.Equal(t, http.MethodGet, r.Method)
			assert.Equal(t, "/backup/status/job", r.URL.Path)
			assert.Empty(t, body)
			_, _ = io.WriteString(w, `{"status":"Succeeded"}`)
		default:
			t.Errorf("unexpected send %d", n)
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	server.TLS = &tls.Config{ClientAuth: tls.RequestClientCert}
	server.StartTLS()
	defer server.Close()

	var acquisitions int
	cred := backupCredentialFunc(func(_ context.Context, tro policy.TokenRequestOptions) (azcore.AccessToken, error) {
		acquisitions++
		assert.Equal(t, "hsm-tenant", tro.TenantID)
		assert.Equal(t, []string{"https://managedhsm.azure.net/.default"}, tro.Scopes)
		assert.True(t, tro.EnableCAE)
		assert.True(t, tro.EnableMTLSPoP)
		return azcore.AccessToken{Token: "fixture", ExpiresOn: time.Now().Add(time.Hour), BindingCertificate: &server.TLS.Certificates[0]}, nil
	})
	client, err := backup.NewClient(server.URL, cred, &backup.ClientOptions{
		DisableChallengeResourceVerification: true, // loopback TLS server
		ClientOptions: azcore.ClientOptions{Transport: &http.Client{Transport: runtime.NewTokenBindingTransport(&runtime.TokenBindingTransportOptions{
			TLSClientConfig: server.Client().Transport.(*http.Transport).TLSClientConfig,
		})}},
	})
	require.NoError(t, err)
	poller, err := client.BeginFullBackup(context.Background(), backup.SASTokenParameters{
		StorageResourceURI: to.Ptr("https://storage.example/backup"), UseManagedIdentity: to.Ptr(true),
	}, nil)
	require.NoError(t, err)
	_, err = poller.Poll(context.Background())
	require.NoError(t, err)
	require.True(t, poller.Done())
	require.Equal(t, int32(3), calls.Load())
	require.Equal(t, 1, acquisitions)
}
