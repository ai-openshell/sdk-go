// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package converter

import (
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
)

// SecretFromProto converts secret metadata into its SDK representation.
func SecretFromProto(secret *pb.Secret) *types.Secret {
	if secret == nil {
		return nil
	}

	metadata := secret.GetMetadata()
	result := &types.Secret{
		ID:                metadata.GetId(),
		Name:              metadata.GetName(),
		CreatedAt:         TimeFromProto(metadata.GetCreatedTime()),
		Labels:            CopyStringMap(metadata.GetLabels()),
		Annotations:       CopyStringMap(metadata.GetAnnotations()),
		ResourceVersion:   metadata.GetResourceVersion(),
		Workspace:         metadata.GetWorkspace(),
		DeletionTimestamp: TimePtrFromProto(metadata.GetDeletionTime()),
		Description:       secret.GetDescription(),
		ValueUpdateTime:   TimeFromProto(secret.GetValueUpdateTime()),
	}
	if refreshUse := secret.GetRefreshUse(); refreshUse != nil {
		result.RefreshUse = &types.SecretRefreshUse{
			AllowedEndpoints: CopyStringSlice(refreshUse.GetAllowedEndpoints()),
		}
	}
	return result
}
