// Copyright (c) Microsoft Corporation. All rights reserved.
// Licensed under the MIT License. See License.txt in the project root for license information.

package changelog

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type packageMetadata struct {
	APIVersions map[string]string `json:"apiVersions"`
}

// readAPIVersions reads the apiVersions map from <modulePath>/testdata/_metadata.json.
// If the file does not exist or has no apiVersions entries, it returns nil without error.
func readAPIVersions(modulePath string) (map[string]string, error) {
	metadataPath := filepath.Join(modulePath, "testdata", "_metadata.json")
	data, err := os.ReadFile(metadataPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to read metadata file %s: %w", metadataPath, err)
	}

	var meta packageMetadata
	if err := json.Unmarshal(data, &meta); err != nil {
		return nil, fmt.Errorf("failed to parse metadata file %s: %w", metadataPath, err)
	}

	if len(meta.APIVersions) == 0 {
		return nil, nil
	}

	result := make(map[string]string, len(meta.APIVersions))
	for k, v := range meta.APIVersions {
		service := strings.TrimSpace(k)
		version := strings.TrimSpace(v)
		if service == "" || version == "" {
			continue
		}
		result[service] = version
	}
	if len(result) == 0 {
		return nil, nil
	}
	return result, nil
}

// formatAPIVersions formats the apiVersions map into a changelog bullet item.
func formatAPIVersions(apiVersions map[string]string) string {
	keys := make([]string, 0, len(apiVersions))
	for k, v := range apiVersions {
		if strings.TrimSpace(k) == "" || strings.TrimSpace(v) == "" {
			continue
		}
		keys = append(keys, k)
	}
	if len(keys) == 0 {
		return ""
	}
	sort.Strings(keys)

	entries := make([]string, len(keys))
	for i, k := range keys {
		entries[i] = fmt.Sprintf("%s to `%s`", strings.TrimSpace(k), strings.TrimSpace(apiVersions[k]))
	}

	switch len(entries) {
	case 1:
		return fmt.Sprintf("Package API version: %s.", entries[0])
	case 2:
		return fmt.Sprintf("Package API versions: %s and %s.", entries[0], entries[1])
	default:
		return fmt.Sprintf("Package API versions: %s, and %s.", strings.Join(entries[:len(entries)-1], ", "), entries[len(entries)-1])
	}
}
