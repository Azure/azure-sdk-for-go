// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"encoding/json"
	"errors"
	"strings"
)

// Query is SQL query text with optional parameters. Values are immutable and can be shared.
// The zero value is invalid; use [NewQuery] to supply query text.
type Query struct {
	text       string
	parameters []queryParameter
}

type queryParameter struct {
	Name  string          `json:"name"`
	Value json.RawMessage `json:"value"`
}

// NewQuery creates a query. Empty or whitespace-only text is rejected when fetching a page.
func NewQuery(text string) Query {
	return Query{text: text}
}

// WithParameter returns a new query with a JSON snapshot of value, replacing any parameter
// with the same name. Names must start with @; values must be JSON-serializable.
func (q Query) WithParameter(name string, value any) (Query, error) {
	if len(name) < 2 || name[0] != '@' || strings.ContainsAny(name, " \t\r\n\x00") {
		return Query{}, errors.New("azcosmos: query parameter name must start with @ and contain no whitespace or NUL")
	}
	encoded, err := json.Marshal(value)
	if err != nil {
		return Query{}, &Error{Code: CodeSerializationFailed, Message: "encoding query parameter", cause: err}
	}
	parameters := append([]queryParameter(nil), q.parameters...)
	for i := range parameters {
		if parameters[i].Name == name {
			parameters[i].Value = encoded
			q.parameters = parameters
			return q, nil
		}
	}
	parameters = append(parameters, queryParameter{Name: name, Value: encoded})
	q.parameters = parameters
	return q, nil
}

func (q Query) body() ([]byte, error) {
	if strings.TrimSpace(q.text) == "" {
		return nil, errors.New("azcosmos: query text must not be empty")
	}
	return json.Marshal(struct {
		Query      string           `json:"query"`
		Parameters []queryParameter `json:"parameters,omitempty"`
	}{q.text, q.parameters})
}

// FeedScope identifies the partitions targeted by a query or change feed. The zero value is invalid.
type FeedScope struct {
	partitionKey  PartitionKey
	fullContainer bool
	feedRange     FeedRange
	rangeScope    bool
}

// NewFeedScopeForFeedRange targets exactly the supplied effective-partition-key interval, for
// example one range returned by ContainerClient.GetFeedRanges. A range built from a complete
// partition key is a single effective-partition-key point, which the service cannot read;
// use NewFeedScopeForPartitionKey for one logical partition.
// Checkpoints do not record the range, so resume with the same container, query or change-feed
// mode, start position and feed range.
func NewFeedScopeForFeedRange(feedRange FeedRange) FeedScope {
	return FeedScope{feedRange: feedRange, rangeScope: true}
}

func (s FeedScope) validate() error {
	if s.rangeScope {
		return s.feedRange.validate()
	}
	if !s.fullContainer {
		return validateItemArguments(s.partitionKey)
	}
	return nil
}

// NewFeedScopeForPartitionKey targets one logical partition or a hierarchical key prefix.
// A prefix includes all logical partitions sharing the supplied leading components.
func NewFeedScopeForPartitionKey(partitionKey PartitionKey) FeedScope {
	return FeedScope{partitionKey: partitionKey}
}

// NewFeedScopeForFullContainer targets every partition. Broad feeds can consume substantial RUs.
func NewFeedScopeForFullContainer() FeedScope {
	return FeedScope{fullContainer: true}
}

// QueryPlanMode selects the query-plan provider.
type QueryPlanMode string

const (
	// QueryPlanModeLocalPreferred uses local planning with the driver's gateway fallback.
	QueryPlanModeLocalPreferred QueryPlanMode = "LocalPreferred"
	// QueryPlanModeGatewayOnly requests query plans from the gateway.
	QueryPlanModeGatewayOnly QueryPlanMode = "GatewayOnly"
)

// FeedOptions configures pagination and resumption.
type FeedOptions struct {
	// PageSizeHint is a positive maximum-item-count hint, not a guaranteed page size.
	// Zero uses the driver default. Negative values are invalid.
	PageSizeHint int32

	// ContinuationToken resumes the same operation, scope and mode.
	// Empty starts a fresh operation. Tokens are opaque and must not be modified.
	ContinuationToken string

	// MaxFanOut limits physical partitions at initial setup. Zero uses the native default (100).
	// Resumption and subsequent partition splits do not recheck this limit.
	MaxFanOut uint32
}

// QueryOptions configures item queries. A nil *QueryOptions selects defaults.
type QueryOptions struct {
	// Operation holds shared settings. Its timeout applies separately to each page fetch.
	// Query encoding follows an explicit request preference or ClientOptions.BinaryEncoding.
	// Native code converts binary responses to text JSON items automatically.
	Operation OperationOptions

	// Feed controls page size and resumption.
	Feed FeedOptions

	// SessionToken overrides the client's captured session token. Empty uses the client's token.
	SessionToken SessionToken

	// QueryPlanMode selects the provider. Zero uses LocalPreferred.
	QueryPlanMode QueryPlanMode

	// PopulateIndexMetrics requests decoded index-utilization metrics. Nil uses the driver default.
	PopulateIndexMetrics *bool

	// PopulateQueryMetrics requests query execution metrics. Nil uses the driver default.
	PopulateQueryMetrics *bool
}
