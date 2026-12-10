// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"context"
	"testing"

	v1 "github.com/ai-openshell/sdk-go/openshell/v1"
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSecretCreateGetDelete(t *testing.T) {
	client, _ := newTestSecretClient()
	ctx := context.Background()

	created, err := client.Create(ctx, "team-a", &types.SecretCreate{
		Name:        "oauth-client",
		Description: "shared",
		Value:       "s3cret",
		RefreshUse:  &types.SecretRefreshUse{AllowedEndpoints: []string{"https://idp.example/token"}},
		Labels:      map[string]string{"team": "platform"},
	})
	require.NoError(t, err)
	assert.NotEmpty(t, created.ID)
	assert.Equal(t, "team-a", created.Workspace)
	assert.Equal(t, uint64(1), created.ResourceVersion)
	assert.False(t, created.ValueUpdatedAt.IsZero())

	got, err := client.Get(ctx, "team-a", "oauth-client")
	require.NoError(t, err)
	assert.Equal(t, created, got)

	_, err = client.Get(ctx, "other", "oauth-client")
	assert.True(t, types.IsNotFound(err), "secrets are scoped to their workspace")

	_, err = client.Create(ctx, "team-a", &types.SecretCreate{Name: "oauth-client", Value: "x"})
	assert.True(t, types.IsAlreadyExists(err))

	result, err := client.Delete(ctx, "team-a", "oauth-client")
	require.NoError(t, err)
	assert.Equal(t, types.DeletionCompleted, result.Outcome)

	_, err = client.Delete(ctx, "team-a", "oauth-client")
	assert.True(t, types.IsNotFound(err))
	result, err = client.Delete(ctx, "team-a", "oauth-client", v1.DeleteOptions{AllowMissing: true})
	require.NoError(t, err)
	assert.Equal(t, types.DeletionAlreadyAbsent, result.Outcome)
}

func TestSecretCreateValidates(t *testing.T) {
	client, _ := newTestSecretClient()
	ctx := context.Background()

	for name, create := range map[string]*types.SecretCreate{
		"nil":             nil,
		"no name":         {Value: "v"},
		"empty value":     {Name: "s"},
		"empty endpoints": {Name: "s", Value: "v", RefreshUse: &types.SecretRefreshUse{}},
	} {
		_, err := client.Create(ctx, "default", create)
		assert.True(t, types.IsInvalidArgument(err), name)
	}
}

func TestSecretCreateDeepCopies(t *testing.T) {
	client, _ := newTestSecretClient()
	create := &types.SecretCreate{
		Name:       "s",
		Value:      "v",
		RefreshUse: &types.SecretRefreshUse{AllowedEndpoints: []string{"https://idp.example/token"}},
		Labels:     map[string]string{"k": "v"},
	}
	_, err := client.Create(context.Background(), "default", create)
	require.NoError(t, err)

	create.Labels["k"] = "mutated"
	create.RefreshUse.AllowedEndpoints[0] = "mutated"
	got, err := client.Get(context.Background(), "default", "s")
	require.NoError(t, err)
	assert.Equal(t, "v", got.Labels["k"])
	assert.Equal(t, "https://idp.example/token", got.RefreshUse.AllowedEndpoints[0])
}

func TestSecretClosedClient(t *testing.T) {
	client := newFakeSecretClient(newobjectStore(secretName, copySecret), func() bool { return true })
	ctx := context.Background()

	_, err := client.Create(ctx, "default", &types.SecretCreate{Name: "s", Value: "v"})
	assert.True(t, types.IsUnavailable(err))
	_, err = client.Get(ctx, "default", "s")
	assert.True(t, types.IsUnavailable(err))
	_, err = client.Delete(ctx, "default", "s")
	assert.True(t, types.IsUnavailable(err))
}
