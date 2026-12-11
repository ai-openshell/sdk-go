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

	result := &types.Secret{
		Description:    secret.GetDescription(),
		ValueUpdatedAt: TimeFromProto(secret.GetValueUpdateTime()),
	}
	if metadata := secret.GetMetadata(); metadata != nil {
		result.ID = metadata.GetId()
		result.Name = metadata.GetName()
		result.CreatedAt = TimeFromProto(metadata.GetCreatedTime())
		result.Labels = CopyStringMap(metadata.GetLabels())
		result.Annotations = CopyStringMap(metadata.GetAnnotations())
		result.ResourceVersion = metadata.GetResourceVersion()
		result.Workspace = metadata.GetWorkspace()
		result.DeletionTimestamp = TimePtrFromProto(metadata.GetDeletionTime())
	}
	if refreshUse := secret.GetRefreshUse(); refreshUse != nil {
		result.RefreshUse = &types.SecretRefreshUse{
			AllowedEndpoints: CopyStringSlice(refreshUse.GetAllowedEndpoints()),
		}
	}
	return result
}

// SecretCreateToProto converts a new SDK secret into its protobuf request.
// Workspace scope is populated by the client.
func SecretCreateToProto(secret *types.SecretCreate) *pb.CreateSecretRequest {
	if secret == nil {
		return nil
	}
	return &pb.CreateSecretRequest{
		Name:        secret.Name,
		Description: secret.Description,
		Value:       secret.Value,
		RefreshUse:  secretRefreshUseToProto(secret.RefreshUse),
		Labels:      CopyStringMap(secret.Labels),
		RequestId:   secret.RequestID,
	}
}

func secretRefreshUseToProto(refreshUse *types.SecretRefreshUse) *pb.SecretRefreshUse {
	if refreshUse == nil {
		return nil
	}
	return &pb.SecretRefreshUse{AllowedEndpoints: CopyStringSlice(refreshUse.AllowedEndpoints)}
}

// SecretUpdateToProto converts a partial SDK secret update into its protobuf
// representation. Workspace scope and name are populated by the client.
func SecretUpdateToProto(update *types.SecretUpdate) *pb.UpdateSecretRequest {
	if update == nil {
		return nil
	}

	request := &pb.UpdateSecretRequest{
		Value:                   copyStringPtr(update.Value),
		Description:             copyStringPtr(update.Description),
		ExpectedResourceVersion: uint64PtrIfNonzero(update.ExpectedResourceVersion),
		RequestId:               update.RequestID,
	}
	if update.Labels != nil {
		request.Labels = &pb.SecretLabels{Labels: CopyStringMap(update.Labels)}
	}
	return request
}

func copyStringPtr(value *string) *string {
	if value == nil {
		return nil
	}
	result := *value
	return &result
}

func uint64PtrIfNonzero(value uint64) *uint64 {
	if value == 0 {
		return nil
	}
	result := value
	return &result
}
