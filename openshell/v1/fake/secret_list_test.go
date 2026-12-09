// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"context"
	"testing"
	"time"

	v1 "github.com/ai-openshell/sdk-go/openshell/v1"
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFakeListSecretsFiltersAndResumes(t *testing.T) {
	client := NewClient()
	deletedAt := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	fixture := &types.Secret{
		Name:              "a",
		Workspace:         "ignored",
		Labels:            map[string]string{"env": "dev", "team": ""},
		Annotations:       map[string]string{"owner": "ops"},
		RefreshUse:        &types.SecretRefreshUse{AllowedEndpoints: []string{"https://example.test/token"}},
		DeletionTimestamp: &deletedAt,
	}
	client.AddSecret("team-a", fixture)
	fixture.Labels["env"] = "mutated"
	fixture.Annotations["owner"] = "mutated"
	fixture.RefreshUse.AllowedEndpoints[0] = "mutated"
	*fixture.DeletionTimestamp = time.Time{}
	client.AddSecret("team-a", &types.Secret{Name: "b", Labels: map[string]string{"env": "dev", "team": ""}})
	client.AddSecret("team-a", &types.Secret{Name: "missing-team-label", Labels: map[string]string{"env": "dev"}})
	client.AddSecret("team-b", &types.Secret{Name: "other", Labels: map[string]string{"env": "dev", "team": ""}})
	client.AddSecret("team-a/sub", &types.Secret{Name: "nested-workspace", Labels: map[string]string{"env": "dev", "team": ""}})

	options := v1.ListOptions{PageSize: 1, LabelSelector: "env=dev,team="}
	pager, err := client.Secrets().List("team-a", options)
	require.NoError(t, err)
	first, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	require.Len(t, first.Items, 1)
	require.NotEmpty(t, first.NextPageToken)
	secret := first.Items[0]
	assert.Equal(t, "a", secret.Name)
	assert.Equal(t, "team-a", secret.Workspace)
	assert.Equal(t, "dev", secret.Labels["env"])
	assert.Equal(t, "ops", secret.Annotations["owner"])
	assert.Equal(t, []string{"https://example.test/token"}, secret.RefreshUse.AllowedEndpoints)
	assert.False(t, secret.DeletionTimestamp.IsZero())
	secret.Labels["env"] = "returned result mutation"

	options.PageSize = 1001
	options.PageToken = first.NextPageToken
	items, err := client.Secrets().ListAll(t.Context(), "team-a", options)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "b", items[0].Name)

	_, err = client.Secrets().List("team-b", options)
	assert.True(t, v1.IsInvalidArgument(err), "%v", err)
	options.LabelSelector = "env=dev"
	_, err = client.Secrets().List("team-a", options)
	assert.True(t, v1.IsInvalidArgument(err), "%v", err)
	options.PageToken = ""
	items, err = client.Secrets().ListAll(t.Context(), "team-a", options)
	require.NoError(t, err)
	require.Len(t, items, 3)
	assert.Equal(t, "dev", items[0].Labels["env"])
}

func TestFakeListSecretsErrors(t *testing.T) {
	client := NewClient()
	_, err := client.Secrets().List("", v1.ListOptions{})
	assert.True(t, v1.IsInvalidArgument(err), "%v", err)
	_, err = client.Secrets().List("team-a", v1.ListOptions{AllWorkspaces: true})
	assert.True(t, v1.IsInvalidArgument(err), "%v", err)
	_, err = client.Secrets().List("team-a", v1.ListOptions{PageSize: -1})
	assert.True(t, v1.IsInvalidArgument(err), "%v", err)
	_, err = client.Secrets().List("team-a", v1.ListOptions{LabelSelector: "invalid"})
	assert.True(t, v1.IsInvalidArgument(err), "%v", err)
	require.NoError(t, client.Close())
	_, err = client.Secrets().List("team-a")
	assert.True(t, v1.IsUnavailable(err), "%v", err)
}

func TestFakeListSecretsStopsOnCancellationAndClose(t *testing.T) {
	client := NewClient()
	client.AddSecret("team-a", &types.Secret{Name: "test-secret"})
	pager, err := client.Secrets().List("team-a")
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	page, err := pager.NextPage(ctx)
	assert.Nil(t, page)
	assert.True(t, v1.IsCancelled(err), "%v", err)

	require.NoError(t, client.Close())
	page, err = pager.NextPage(t.Context())
	assert.Nil(t, page)
	assert.True(t, v1.IsUnavailable(err), "%v", err)
}

func TestFakeSecretsListAfterUpdate(t *testing.T) {
	client := NewClient()
	client.AddSecret("team-a", &types.Secret{Name: "shared", ResourceVersion: 1})
	client.AddSecret("team-b", &types.Secret{Name: "shared", ResourceVersion: 1})
	var sdk v1.ClientInterface = client
	secrets := sdk.Secrets()

	value := "synthetic-test-value"
	updated, err := secrets.Update(t.Context(), "team-a", "shared", &v1.SecretUpdate{
		Value:                   &value,
		Labels:                  map[string]string{"env": "test"},
		ExpectedResourceVersion: 1,
	})
	require.NoError(t, err)
	require.NotZero(t, updated.ValueUpdatedAt)
	require.Equal(t, uint64(2), updated.ResourceVersion)

	options := v1.ListOptions{LabelSelector: "env=test"}
	items, err := secrets.ListAll(t.Context(), "team-a", options)
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, updated, items[0])

	items, err = secrets.ListAll(t.Context(), "team-b", options)
	require.NoError(t, err)
	assert.Empty(t, items)
}
