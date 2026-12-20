//
// Copyright (C) 2026 IOTech Ltd
//
// SPDX-License-Identifier: Apache-2.0

package utils

import (
	"fmt"
	"path"
	"strings"

	"github.com/edgexfoundry/go-mod-core-contracts/v4/errors"

	"github.com/edgexfoundry/edgex-go/internal/core/keeper/constants"
)

// FlattenKeys enumerates the child keys that AddKeeperKeys derives from a
// flatten=true request and validates each of them. It mirrors the traversal of
// the database clients (updateMultiKVSInTx for Postgres and its Redis
// counterpart), which builds the child keys by joining the requested key with
// the field names of the JSON object without ever applying ValidateKeys to
// them. Without this check a flatten request can create keys containing
// characters that the direct (non-flatten) write path rejects, e.g. a field
// name with ':', '+', '#' or whitespace. Such keys cannot be read, updated or
// deleted through the API again (every request with an invalid key is
// rejected), and a poisoned key inside a watched configuration subtree breaks
// the configuration decoding of the services watching it. Field names and the
// requested key itself must also not contain "." or ".." components, and a
// field name must resolve to a strict descendant of the requested key,
// otherwise path.Join would write outside of, or back onto, the requested
// subtree while the Redis client stores the literal key. A JSON null value
// derives no key and is skipped, as in the database traversal, and two field
// names must not derive the same key (e.g. "a" and "a/"), because the database
// clients would then store either value depending on the map iteration order.
func FlattenKeys(key string, value any) ([]string, errors.EdgeX) {
	if hasDotPathComponent(key) {
		// path.Join (used by the Postgres client) cleans "." and ".."
		// components of the requested key as well, so flattening
		// "edgex/v4/test/.." would write outside the requested subtree while
		// the Redis client keeps the literal component. Reject the request.
		return nil, errors.NewCommonEdgeX(errors.KindContractInvalid,
			fmt.Sprintf("key '%s' must not contain '.' or '..' path components", key), nil)
	}
	var keys []string
	var offending string
	if err := flattenKeys(key, value, &keys, &offending); err != nil {
		return nil, errors.NewCommonEdgeX(errors.KindContractInvalid,
			fmt.Sprintf("flatten value contains an invalid key field name '%s' for key '%s': %s", offending, key, err.Error()), nil)
	}
	if duplicate, ok := findDuplicateKey(keys); ok {
		return nil, errors.NewCommonEdgeX(errors.KindContractInvalid,
			fmt.Sprintf("flatten value for key '%s' derives the child key '%s' from more than one field name", key, duplicate), nil)
	}
	if len(keys) == 0 {
		// the value is an empty JSON object, which creates no keys
		return keys, nil
	}
	return keys, nil
}

func flattenKeys(currentKey string, value any, keys *[]string, offending *string) error {
	switch value.(type) {
	case nil:
		// JSON null; the database clients write no key for it
		return nil
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, string, []any:
		if !constants.KeyAllowedCharsRegex.MatchString(currentKey) {
			*offending = currentKey
			return errors.NewCommonEdgeX(errors.KindContractInvalid, "invalid key", nil)
		}
		*keys = append(*keys, currentKey)
	case map[string]any:
		for innerKey, element := range value.(map[string]any) {
			if innerKey == "" {
				*offending = innerKey
				return errors.NewCommonEdgeX(errors.KindContractInvalid, "empty field name", nil)
			}
			// path.Join (used by the Postgres client) cleans "." and ".."
			// components and collapses slash-only names such as "/" back onto
			// the current key, so such a field name derives a key that differs
			// from the literal traversal the Redis client performs and may
			// overwrite the requested key or fall outside the requested
			// subtree. Only accept field names that resolve to a strict
			// descendant of the current key.
			if hasDotPathComponent(innerKey) || !isStrictDescendant(currentKey, path.Join(currentKey, innerKey)) {
				*offending = innerKey
				return errors.NewCommonEdgeX(errors.KindContractInvalid, "invalid child key", nil)
			}
			// skip empty inner objects, mirroring the database traversal which
			// does not create keys for them
			if eleMap, ok := element.(map[string]any); ok && len(eleMap) == 0 {
				continue
			}
			if err := flattenKeys(path.Join(currentKey, innerKey), element, keys, offending); err != nil {
				return err
			}
		}
	default:
		*offending = currentKey
		return errors.NewCommonEdgeX(errors.KindContractInvalid, "unsupported value type", nil)
	}
	return nil
}

// isStrictDescendant reports whether child is a strict descendant of parent in
// the slash-separated key space.
func isStrictDescendant(parent, child string) bool {
	parent = path.Clean(parent)
	if parent == "/" {
		return child != "/" && strings.HasPrefix(child, "/")
	}
	return strings.HasPrefix(child, parent+"/")
}

// findDuplicateKey returns the first key that occurs more than once in keys.
func findDuplicateKey(keys []string) (string, bool) {
	seen := make(map[string]struct{}, len(keys))
	for _, k := range keys {
		if _, ok := seen[k]; ok {
			return k, true
		}
		seen[k] = struct{}{}
	}
	return "", false
}

// hasDotPathComponent reports whether a field name contains a "." or ".."
// path component.
func hasDotPathComponent(fieldName string) bool {
	for _, component := range strings.Split(fieldName, "/") {
		if component == "." || component == ".." {
			return true
		}
	}
	return false
}
