// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package converter

import (
	"testing"
	"time"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	dm "github.com/ai-openshell/sdk-go/proto/datamodelv1"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestSecretFromProto(t *testing.T) {
	createdAt := time.Date(2026, time.November, 25, 7, 23, 0, 0, time.UTC)
	updatedAt := createdAt.Add(time.Hour)
	deletedAt := updatedAt.Add(time.Hour)
	secret := &pb.Secret{
		Metadata: &dm.ObjectMeta{
			Id:              "secret-1",
			Name:            "api-key",
			CreatedTime:     timestamppb.New(createdAt),
			Labels:          map[string]string{"environment": "production"},
			Annotations:     map[string]string{"owner": "platform"},
			ResourceVersion: 7,
			Workspace:       "default",
			DeletionTime:    timestamppb.New(deletedAt),
		},
		Description: "provider API key",
		RefreshUse: &pb.SecretRefreshUse{
			AllowedEndpoints: []string{"https://auth.example.com/token"},
		},
		ValueUpdateTime: timestamppb.New(updatedAt),
	}

	result := SecretFromProto(secret)

	require.NotNil(t, result)
	assert.Equal(t, "secret-1", result.ID)
	assert.Equal(t, "api-key", result.Name)
	assert.Equal(t, createdAt, result.CreatedAt)
	assert.Equal(t, uint64(7), result.ResourceVersion)
	assert.Equal(t, "default", result.Workspace)
	require.NotNil(t, result.DeletionTimestamp)
	assert.Equal(t, deletedAt, *result.DeletionTimestamp)
	assert.Equal(t, "provider API key", result.Description)
	assert.Equal(t, updatedAt, result.ValueUpdatedAt)
	assert.Equal(t, map[string]string{"environment": "production"}, result.Labels)
	assert.Equal(t, map[string]string{"owner": "platform"}, result.Annotations)
	require.NotNil(t, result.RefreshUse)
	assert.Equal(t, []string{"https://auth.example.com/token"}, result.RefreshUse.AllowedEndpoints)
}

func TestSecretFromProtoDeepCopiesCollections(t *testing.T) {
	secret := &pb.Secret{
		Metadata: &dm.ObjectMeta{
			Labels:      map[string]string{"environment": "production"},
			Annotations: map[string]string{"owner": "platform"},
		},
		RefreshUse: &pb.SecretRefreshUse{AllowedEndpoints: []string{"https://auth.example.com/token"}},
	}

	result := SecretFromProto(secret)
	secret.Metadata.Labels["environment"] = "mutated"
	secret.Metadata.Annotations["owner"] = "mutated"
	secret.RefreshUse.AllowedEndpoints[0] = "https://mutated.example.com"

	assert.Equal(t, "production", result.Labels["environment"])
	assert.Equal(t, "platform", result.Annotations["owner"])
	assert.Equal(t, "https://auth.example.com/token", result.RefreshUse.AllowedEndpoints[0])
}

func TestSecretFromProtoNil(t *testing.T) {
	assert.Nil(t, SecretFromProto(nil))
}

func TestSecretUpdateToProto(t *testing.T) {
	value := "new-value"
	description := "rotated"
	version := uint64(12)
	update := &types.SecretUpdate{
		Value:                   &value,
		Description:             &description,
		Labels:                  map[string]string{"rotation": "complete"},
		ExpectedResourceVersion: version,
		RequestID:               "934a7e0d-d9ba-4c7e-b606-e2e686768093",
	}

	request := SecretUpdateToProto(update)

	require.NotNil(t, request)
	require.NotNil(t, request.Value)
	require.NotNil(t, request.Description)
	require.NotNil(t, request.Labels)
	require.NotNil(t, request.ExpectedResourceVersion)
	assert.Equal(t, value, *request.Value)
	assert.Equal(t, description, *request.Description)
	assert.Equal(t, map[string]string{"rotation": "complete"}, request.Labels.Labels)
	assert.Equal(t, version, *request.ExpectedResourceVersion)
	assert.Equal(t, update.RequestID, request.RequestId)

	value = "mutated"
	description = "mutated"
	update.ExpectedResourceVersion = 99
	update.Labels["rotation"] = "mutated"
	assert.Equal(t, "new-value", *request.Value)
	assert.Equal(t, "rotated", *request.Description)
	assert.Equal(t, uint64(12), *request.ExpectedResourceVersion)
	assert.Equal(t, "complete", request.Labels.Labels["rotation"])
}

func TestSecretUpdateToProtoPreservesPresence(t *testing.T) {
	request := SecretUpdateToProto(&types.SecretUpdate{Labels: map[string]string{}})

	require.NotNil(t, request.Labels)
	assert.Empty(t, request.Labels.Labels)
	assert.Nil(t, request.Value)
	assert.Nil(t, request.Description)
	assert.Nil(t, request.ExpectedResourceVersion)
}

func TestSecretUpdateToProtoOmitsZeroResourceVersion(t *testing.T) {
	request := SecretUpdateToProto(&types.SecretUpdate{ExpectedResourceVersion: 0})

	assert.Nil(t, request.ExpectedResourceVersion)
}

func TestSecretUpdateToProtoNil(t *testing.T) {
	assert.Nil(t, SecretUpdateToProto(nil))
}
