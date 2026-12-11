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
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestSecretFromProtoCopiesMetadata(t *testing.T) {
	createdAt := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	updatedAt := createdAt.Add(time.Hour)
	deletedAt := updatedAt.Add(time.Hour)
	protoSecret := &pb.Secret{
		Metadata: &dm.ObjectMeta{
			Id:              "secret-id",
			Name:            "test-secret",
			Workspace:       "team-a",
			CreatedTime:     timestamppb.New(createdAt),
			DeletionTime:    timestamppb.New(deletedAt),
			Labels:          map[string]string{"env": "dev"},
			Annotations:     map[string]string{"owner": "ops"},
			ResourceVersion: 3,
		},
		Description:     "test metadata",
		RefreshUse:      &pb.SecretRefreshUse{AllowedEndpoints: []string{"https://example.test/token"}},
		ValueUpdateTime: timestamppb.New(updatedAt),
	}

	secret := SecretFromProto(protoSecret)
	protoSecret.Metadata.Labels["env"] = "changed"
	protoSecret.Metadata.Annotations["owner"] = "changed"
	protoSecret.RefreshUse.AllowedEndpoints[0] = "changed"

	assert.Equal(t, &types.Secret{
		ID:                "secret-id",
		Name:              "test-secret",
		Workspace:         "team-a",
		CreatedAt:         createdAt,
		DeletionTimestamp: &deletedAt,
		Labels:            map[string]string{"env": "dev"},
		Annotations:       map[string]string{"owner": "ops"},
		ResourceVersion:   3,
		Description:       "test metadata",
		RefreshUse:        &types.SecretRefreshUse{AllowedEndpoints: []string{"https://example.test/token"}},
		ValueUpdateTime:   updatedAt,
	}, secret)
	assert.Nil(t, SecretFromProto(nil))
	assert.Equal(t, &types.Secret{}, SecretFromProto(&pb.Secret{}))
}
