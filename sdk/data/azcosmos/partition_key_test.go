// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License.

package azcosmos

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/Azure/azure-sdk-for-go/sdk/data/azcosmos/internal/epk"
	"github.com/stretchr/testify/require"
)

func TestSerialization(t *testing.T) {
	validTypes := map[string]PartitionKey{
		"[10.5]":            NewPartitionKeyNumber(float64(10.5)),
		"[10]":              NewPartitionKeyNumber(float64(10)),
		"[\"some string\"]": NewPartitionKeyString("some string"),
		"[true]":            NewPartitionKeyBool(true),
		"[false]":           NewPartitionKeyBool(false),
		"[null]":            NullPartitionKey,
	}

	for expectedSerialization, pk := range validTypes {
		if len(pk.values) != 1 {
			t.Errorf("Expected partition key to have 1 component, but it has %v", len(pk.values))
		}

		serialization, err := pk.toJsonString()
		if err != nil {
			t.Errorf("Failed to serialize PK for %v, got %v", pk, err)
		}

		if serialization != expectedSerialization {
			t.Errorf("Expected serialization %v, but got %v", expectedSerialization, serialization)
		}
	}
}

func TestPartitionKeyStringEscaping(t *testing.T) {
	for _, tt := range []struct {
		name  string
		value string
	}{
		{"supplementary", "smile \U0001f600"},
		{"control", "\x00\x01\a\v\x1f\x7f"},
		{"mixed", "café\t\"\\\n\U00010000\U0010ffff"},
		{"literal escapes", `\u0001\U0001f600\x7f`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pk := NewPartitionKeyString("tenant").AppendString(tt.value).AppendNumber(42)
			header, err := pk.toJsonString()
			require.NoError(t, err)
			require.Regexp(t, `^[\x20-\x7e]+$`, header)

			var values []interface{}
			require.NoError(t, json.Unmarshal([]byte(header), &values))
			require.Equal(t, pk.values, values)
		})
	}
}

func TestPartitionKeyAppends(t *testing.T) {
	validTypes := map[string]PartitionKey{
		"[\"key0\"]":           NewPartitionKey().AppendString("key0"),
		"[true]":               NewPartitionKey().AppendBool(true),
		"[false]":              NewPartitionKey().AppendBool(false),
		"[10.5]":               NewPartitionKey().AppendNumber(10.5),
		"[10]":                 NewPartitionKey().AppendNumber(10),
		"[null]":               NewPartitionKey().AppendNull(),
		"[\"key0\",true,10.5]": NewPartitionKey().AppendString("key0").AppendBool(true).AppendNumber(10.5),
		"[null,null,null]":     NewPartitionKey().AppendNull().AppendNull().AppendNull(),
	}

	for expectedSerialization, pk := range validTypes {
		if len(pk.values) < 1 {
			t.Errorf("Expected partition key to have at least 1 component, but it has %v", len(pk.values))
		}

		serialization, err := pk.toJsonString()
		if err != nil {
			t.Errorf("Failed to serialize PK for %v, got %v", pk, err)
		}

		if serialization != expectedSerialization {
			t.Errorf("Expected serialization %v, but got %v", expectedSerialization, serialization)
		}
	}
}

func TestPartitionKeyEquality(t *testing.T) {
	pk := NewPartitionKeyNumber(float64(10.5))
	pk2 := NewPartitionKeyNumber(float64(10.5))

	if !reflect.DeepEqual(pk, pk2) {
		t.Errorf("Expected %v to equal %v", pk, pk2)
	}

	pk = NewPartitionKeyNumber(float64(50))
	pk2 = NewPartitionKeyNumber(float64(50))

	if !reflect.DeepEqual(pk, pk2) {
		t.Errorf("Expected %v to equal %v", pk, pk2)
	}

	pk = NewPartitionKeyBool(true)
	pk2 = NewPartitionKeyBool(true)

	if !reflect.DeepEqual(pk, pk2) {
		t.Errorf("Expected %v to equal %v", pk, pk2)
	}

	pk = NewPartitionKeyBool(false)
	pk2 = NewPartitionKeyBool(false)

	if !reflect.DeepEqual(pk, pk2) {
		t.Errorf("Expected %v to equal %v", pk, pk2)
	}

	pk = NewPartitionKeyString("some string")
	pk2 = NewPartitionKeyString("some string")

	if !reflect.DeepEqual(pk, pk2) {
		t.Errorf("Expected %v to equal %v", pk, pk2)
	}

	pk = NullPartitionKey
	pk2 = NullPartitionKey
	if !reflect.DeepEqual(pk, pk2) {
		t.Errorf("Expected %v to equal %v", pk, pk2)
	}
}

// TestComputeEffectivePartitionKey verifies that the computeEffectivePartitionKey
// method on PartitionKey correctly delegates to the internal/epk package.
func TestComputeEffectivePartitionKey(t *testing.T) {
	// V1 Hash delegates to the routing EPK encoder.
	pk := NewPartitionKeyString("hello")
	result := pk.computeEffectivePartitionKey(PartitionKeyKindHash, 1)
	require.Equal(t, epk.ComputeV1([]interface{}{"hello"}), result.EPK)

	// V2 Hash: null → known hash (top 2 bits masked for routing: 0x77 & 0x3F = 0x37)
	result = NullPartitionKey.computeEffectivePartitionKey(PartitionKeyKindHash, 2)
	require.Equal(t, "378867E4430E67857ACE5C908374FE16", result.EPK)

	// V2 MultiHash: ["a", "b"] → per-component hashes concatenated (each masked)
	multiPK := NewPartitionKey().AppendString("a").AppendString("b")
	result = multiPK.computeEffectivePartitionKey(PartitionKeyKindMultiHash, 2)
	require.Equal(t, "3A5381E1114EB8D3FCC90795045B49B7195644569A78B1E22D200348AF9416CE", result.EPK)

	// Undefined partition key
	emptyPK := NewPartitionKey()
	result = emptyPK.computeEffectivePartitionKey(PartitionKeyKindHash, 1)
	require.Equal(t, "05C1D529E345DC00", result.EPK)
}
