// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore/policy"
)

type sdkExchange struct {
	Auth   string `json:"auth"`
	Status int    `json:"status"`
}

// sdkTrace observes only the sequential cold and cached SDK reads. Never serialize
// requests, responses, or errors: even their URLs and diagnostic headers identify the fixture.
type sdkTrace []sdkExchange

func (s *sdkTrace) Do(req *policy.Request) (*http.Response, error) {
	auth := req.Raw().Header.Get("Authorization")
	binding := req.Raw().Header.Values("x-ms-tokenboundauth")
	var scheme string
	switch {
	case auth == "" && len(binding) == 0:
		scheme = "anonymous"
	case strings.HasPrefix(auth, "mtls_pop ") && slices.Equal(binding, []string{"true"}):
		scheme = "mtls_pop"
	default:
		return nil, errors.New("expected anonymous or certificate-bound SDK request")
	}
	resp, err := req.Next()
	if err == nil {
		*s = append(*s, sdkExchange{scheme, resp.StatusCode})
	}
	return resp, err
}

func (s sdkTrace) write(path, operation string) error {
	switch operation {
	case "GetSecret", "GetKey", "GetSettings":
	default:
		return errors.New("not recording: unknown SDK operation")
	}
	if !slices.Equal(s, sdkTrace{{"anonymous", http.StatusUnauthorized}, {"mtls_pop", http.StatusOK}, {"mtls_pop", http.StatusOK}}) {
		return errors.New("not recording: expected a cold challenge and two successful bound SDK reads")
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	document := struct {
		Version   int      `json:"version"`
		Operation string   `json:"operation"`
		Exchanges sdkTrace `json:"exchanges"`
	}{1, operation, s}
	err = errors.Join(json.NewEncoder(f).Encode(document), f.Close())
	if err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}
