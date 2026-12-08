// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"testing"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFakeSandboxUpdates(t *testing.T) {
	client := NewClient()
	t.Cleanup(func() { assert.NoError(t, client.Close()) })
	client.AddSandbox("team-a", &types.Sandbox{
		Name: "worker", ResourceVersion: 41,
		Spec: types.SandboxSpec{Environment: map[string]string{"LOG_LEVEL": "debug"}},
	})
	sandbox, err := client.Sandboxes().Get(t.Context(), "team-a", "worker")
	require.NoError(t, err)

	updates := client.SandboxUpdates()
	update := types.SandboxUpdate{ExpectedResourceVersion: sandbox.ResourceVersion, Environment: map[string]string{}}
	result, err := updates.UpdateSandbox(t.Context(), "team-a", "worker", update)
	assert.Nil(t, result)
	assert.True(t, types.IsUnimplemented(err), "expected Unimplemented, got %v", err)

	stored, err := client.Sandboxes().Get(t.Context(), "team-a", "worker")
	require.NoError(t, err)
	assert.Equal(t, sandbox, stored)

	require.NoError(t, client.Close())
	result, err = updates.UpdateSandbox(t.Context(), "team-a", "worker", update)
	assert.Nil(t, result)
	assert.True(t, types.IsUnavailable(err), "expected Unavailable, got %v", err)
}
