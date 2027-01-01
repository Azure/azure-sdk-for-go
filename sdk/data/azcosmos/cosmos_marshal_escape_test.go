// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"encoding/json"
	"testing"
)

func TestMarshalJSONEscapesStringFields(t *testing.T) {
	tricky := "a\"b\\c\nd\te\u0001f"

	database := DatabaseProperties{ID: tricky, ResourceID: tricky, SelfLink: tricky}
	data, err := json.Marshal(database)
	if err != nil {
		t.Fatal(err)
	}
	var databaseRoundTrip DatabaseProperties
	if err := json.Unmarshal(data, &databaseRoundTrip); err != nil {
		t.Fatalf("unmarshal database properties %s: %v", data, err)
	}
	if databaseRoundTrip != database {
		t.Errorf("database properties round trip = %+v, want %+v", databaseRoundTrip, database)
	}

	container := ContainerProperties{ID: tricky, ResourceID: tricky, SelfLink: tricky}
	data, err = json.Marshal(container)
	if err != nil {
		t.Fatal(err)
	}
	var containerRoundTrip ContainerProperties
	if err := json.Unmarshal(data, &containerRoundTrip); err != nil {
		t.Fatalf("unmarshal container properties %s: %v", data, err)
	}
	if containerRoundTrip.ID != tricky || containerRoundTrip.ResourceID != tricky || containerRoundTrip.SelfLink != tricky {
		t.Errorf("container properties round trip = %+v, want ID, ResourceID and SelfLink %q", containerRoundTrip, tricky)
	}

	rangeProperties := partitionKeyRange{
		ID:           tricky,
		ResourceID:   tricky,
		MinInclusive: tricky,
		MaxExclusive: tricky,
		SelfLink:     tricky,
		Status:       tricky,
	}
	data, err = json.Marshal(rangeProperties)
	if err != nil {
		t.Fatal(err)
	}
	var rangeRoundTrip partitionKeyRange
	if err := json.Unmarshal(data, &rangeRoundTrip); err != nil {
		t.Fatalf("unmarshal partition key range %s: %v", data, err)
	}
	if rangeRoundTrip.ID != tricky || rangeRoundTrip.ResourceID != tricky || rangeRoundTrip.MinInclusive != tricky || rangeRoundTrip.MaxExclusive != tricky || rangeRoundTrip.SelfLink != tricky || rangeRoundTrip.Status != tricky {
		t.Errorf("partition key range round trip = %+v, want string fields %q", rangeRoundTrip, tricky)
	}

	patch := PatchOperations{condition: &tricky}
	data, err = json.Marshal(patch)
	if err != nil {
		t.Fatal(err)
	}
	var patchRoundTrip struct {
		Condition string `json:"condition"`
	}
	if err := json.Unmarshal(data, &patchRoundTrip); err != nil {
		t.Fatalf("unmarshal patch operations %s: %v", data, err)
	}
	if patchRoundTrip.Condition != tricky {
		t.Errorf("patch condition round trip = %q, want %q", patchRoundTrip.Condition, tricky)
	}

	batchOperation := batchOperationDelete{operationType: tricky, id: tricky}
	data, err = json.Marshal(batchOperation)
	if err != nil {
		t.Fatal(err)
	}
	var batchRoundTrip struct {
		OperationType string `json:"operationType"`
		ID            string `json:"id"`
	}
	if err := json.Unmarshal(data, &batchRoundTrip); err != nil {
		t.Fatalf("unmarshal batch operation %s: %v", data, err)
	}
	if batchRoundTrip.OperationType != tricky || batchRoundTrip.ID != tricky {
		t.Errorf("batch operation round trip = %+v, want operationType and id %q", batchRoundTrip, tricky)
	}
}
