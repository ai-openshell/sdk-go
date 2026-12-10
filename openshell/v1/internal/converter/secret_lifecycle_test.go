// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package converter

import (
	"testing"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSecretCreateToProto(t *testing.T) {
	create := &types.SecretCreate{
		Name:        "oauth-client",
		Description: "shared",
		Value:       "s3cret",
		RefreshUse:  &types.SecretRefreshUse{AllowedEndpoints: []string{"https://idp.example/token"}},
		Labels:      map[string]string{"team": "platform"},
		RequestID:   "req-1",
	}

	req := SecretCreateToProto(create)

	require.NotNil(t, req)
	assert.Equal(t, "oauth-client", req.GetName())
	assert.Equal(t, "shared", req.GetDescription())
	assert.Equal(t, "s3cret", req.GetValue())
	assert.Equal(t, []string{"https://idp.example/token"}, req.GetRefreshUse().GetAllowedEndpoints())
	assert.Equal(t, map[string]string{"team": "platform"}, req.GetLabels())
	assert.Equal(t, "req-1", req.GetRequestId())
	assert.Nil(t, req.GetWorkspaceScope(), "the client sets the workspace scope")

	create.Labels["team"] = "mutated"
	create.RefreshUse.AllowedEndpoints[0] = "mutated"
	assert.Equal(t, "platform", req.GetLabels()["team"], "labels must be deep copied")
	assert.Equal(t, "https://idp.example/token", req.GetRefreshUse().GetAllowedEndpoints()[0], "endpoints must be deep copied")
}

func TestSecretCreateToProtoRevealOnly(t *testing.T) {
	req := SecretCreateToProto(&types.SecretCreate{Name: "break-glass", Value: "v"})

	require.NotNil(t, req)
	assert.Nil(t, req.GetRefreshUse())
	assert.Nil(t, req.GetLabels())
}

func TestSecretCreateToProtoNil(t *testing.T) {
	assert.Nil(t, SecretCreateToProto(nil))
}
