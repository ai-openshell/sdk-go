// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"context"
	"testing"
	"time"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTestSecretClient() (*fakeSecretClient, *objectStore[*types.Secret]) {
	store := newobjectStore(secretName, copySecret)
	return newFakeSecretClient(store, func() bool { return false }), store
}

func TestSecretUpdate(t *testing.T) {
	client, store := newTestSecretClient()
	store.Insert("default", &types.Secret{
		Name:            "api-key",
		Description:     "old description",
		Labels:          map[string]string{"rotation": "pending"},
		ResourceVersion: 3,
		ValueUpdatedAt:  time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC),
		RefreshUse:      &types.SecretRefreshUse{AllowedEndpoints: []string{"https://auth.example.com/token"}},
	})

	value := "new-value"
	description := "rotated"
	version := uint64(3)
	result, err := client.Update(context.Background(), "default", "api-key", &types.SecretUpdate{
		Value:                   &value,
		Description:             &description,
		Labels:                  map[string]string{"rotation": "complete"},
		ExpectedResourceVersion: version,
	})

	require.NoError(t, err)
	assert.Equal(t, "rotated", result.Description)
	assert.Equal(t, map[string]string{"rotation": "complete"}, result.Labels)
	assert.Equal(t, uint64(4), result.ResourceVersion)
	assert.True(t, result.ValueUpdatedAt.After(time.Date(2026, time.November, 1, 0, 0, 0, 0, time.UTC)))
	assert.Equal(t, []string{"https://auth.example.com/token"}, result.RefreshUse.AllowedEndpoints)
}

func TestSecretUpdateClearsLabelsAndDescription(t *testing.T) {
	client, store := newTestSecretClient()
	store.Insert("default", &types.Secret{
		Name:            "api-key",
		Description:     "old description",
		Labels:          map[string]string{"environment": "production"},
		ResourceVersion: 1,
	})
	emptyDescription := ""

	result, err := client.Update(context.Background(), "default", "api-key", &types.SecretUpdate{
		Description: &emptyDescription,
		Labels:      map[string]string{},
	})

	require.NoError(t, err)
	assert.Empty(t, result.Description)
	assert.Empty(t, result.Labels)
	assert.NotNil(t, result.Labels)
}

func TestSecretUpdateDeepCopiesLabels(t *testing.T) {
	client, store := newTestSecretClient()
	store.Insert("default", &types.Secret{Name: "api-key", ResourceVersion: 1})
	labels := map[string]string{"environment": "production"}

	result, err := client.Update(context.Background(), "default", "api-key", &types.SecretUpdate{Labels: labels})
	require.NoError(t, err)
	labels["environment"] = "mutated"
	result.Labels["environment"] = "result-mutated"

	stored, err := store.Get("default", "api-key")
	require.NoError(t, err)
	assert.Equal(t, "production", stored.Labels["environment"])
}

func TestSecretUpdateRejectsResourceVersionMismatch(t *testing.T) {
	client, store := newTestSecretClient()
	store.Insert("default", &types.Secret{Name: "api-key", ResourceVersion: 2})
	version := uint64(1)

	result, err := client.Update(context.Background(), "default", "api-key", &types.SecretUpdate{
		ExpectedResourceVersion: version,
	})

	assert.Nil(t, result)
	require.Error(t, err)
	assert.True(t, types.IsConflict(err))
}

func TestSecretUpdateConcurrentSameVersionSucceedsOnce(t *testing.T) {
	client, store := newTestSecretClient()
	store.Insert("default", &types.Secret{Name: "api-key", ResourceVersion: 1})
	description := "new description"

	for version := uint64(1); version <= 200; version++ {
		assert.Equal(t, 1, countSuccesses(t, func() error {
			_, err := client.Update(context.Background(), "default", "api-key", &types.SecretUpdate{
				ExpectedResourceVersion: version,
				Description:             &description,
			})
			return err
		}))
	}
}

func TestSecretUpdateNoOpPreservesResourceVersion(t *testing.T) {
	client, store := newTestSecretClient()
	store.Insert("default", &types.Secret{
		Name:            "api-key",
		ResourceVersion: 8,
	})

	result, err := client.Update(context.Background(), "default", "api-key", &types.SecretUpdate{
		ExpectedResourceVersion: 8,
	})

	require.NoError(t, err)
	assert.Equal(t, uint64(8), result.ResourceVersion)
	stored, err := store.Get("default", "api-key")
	require.NoError(t, err)
	assert.Equal(t, uint64(8), stored.ResourceVersion)
}

func TestSecretUpdateRejectsEmptyValue(t *testing.T) {
	client, store := newTestSecretClient()
	store.Insert("default", &types.Secret{Name: "api-key", ResourceVersion: 1})
	emptyValue := ""

	result, err := client.Update(context.Background(), "default", "api-key", &types.SecretUpdate{Value: &emptyValue})

	assert.Nil(t, result)
	require.Error(t, err)
	assert.True(t, types.IsInvalidArgument(err))
}

func TestSecretUpdateNotFound(t *testing.T) {
	client, _ := newTestSecretClient()

	result, err := client.Update(context.Background(), "default", "missing", &types.SecretUpdate{})

	assert.Nil(t, result)
	require.Error(t, err)
	assert.True(t, types.IsNotFound(err))
}

func TestSecretUpdateRejectsNilUpdate(t *testing.T) {
	client, _ := newTestSecretClient()

	result, err := client.Update(context.Background(), "default", "api-key", nil)

	assert.Nil(t, result)
	require.Error(t, err)
	assert.True(t, types.IsInvalidArgument(err))
}
