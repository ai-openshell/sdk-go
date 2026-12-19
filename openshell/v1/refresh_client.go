// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"
	"slices"
	"strings"

	"github.com/ai-openshell/sdk-go/openshell/v1/internal/converter"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	"google.golang.org/grpc"
)

type refreshClient struct {
	client pb.OpenShellClient
}

func newRefreshClient(conn grpc.ClientConnInterface) *refreshClient {
	return &refreshClient{client: pb.NewOpenShellClient(conn)}
}

func (r *refreshClient) GetStatus(ctx context.Context, workspace, provider, credentialKey string) ([]*RefreshStatus, error) {
	resp, err := r.client.GetProviderRefreshStatus(ctx, &pb.GetProviderRefreshStatusRequest{
		Provider:       provider,
		CredentialKey:  credentialKey,
		WorkspaceScope: namedWorkspaceScope(workspace),
	})
	if err != nil {
		return nil, converter.FromGRPCError(err)
	}

	statuses := make([]*RefreshStatus, 0, len(resp.GetCredentials()))
	for _, s := range resp.GetCredentials() {
		statuses = append(statuses, converter.RefreshStatusFromProto(s))
	}
	return statuses, nil
}

func (r *refreshClient) Configure(ctx context.Context, workspace string, config *RefreshConfig) (*RefreshStatus, error) {
	if config == nil {
		return nil, &StatusError{Code: ErrorInvalidArgument, Message: "refresh config must not be nil"}
	}
	if err := checkMaterialSecretKeys(config); err != nil {
		return nil, err
	}
	req := converter.RefreshConfigToProto(config)
	req.WorkspaceScope = namedWorkspaceScope(workspace)
	resp, err := r.client.ConfigureProviderRefresh(ctx, req)
	if err != nil {
		return nil, converter.FromGRPCError(err)
	}
	return converter.RefreshStatusFromProto(resp.GetStatus()), nil
}

func (r *refreshClient) Rotate(ctx context.Context, workspace, provider, credentialKey string) (*RefreshStatus, error) {
	resp, err := r.client.RotateProviderCredential(ctx, &pb.RotateProviderCredentialRequest{
		Provider:       provider,
		CredentialKey:  credentialKey,
		WorkspaceScope: namedWorkspaceScope(workspace),
	})
	if err != nil {
		return nil, converter.FromGRPCError(err)
	}
	return converter.RefreshStatusFromProto(resp.GetStatus()), nil
}

func (r *refreshClient) InlineSecrets(ctx context.Context, workspace, provider, credentialKey string) (*RefreshStatus, error) {
	resp, err := r.client.InlineProviderRefreshSecrets(ctx, &pb.InlineProviderRefreshSecretsRequest{
		Provider:       provider,
		CredentialKey:  credentialKey,
		WorkspaceScope: namedWorkspaceScope(workspace),
	})
	if err != nil {
		return nil, converter.FromGRPCError(err)
	}
	return converter.RefreshStatusFromProto(resp.GetStatus()), nil
}

func (r *refreshClient) Delete(ctx context.Context, workspace, provider, credentialKey string, opts ...DeleteOptions) (*DeletionResult, error) {
	resp, err := r.client.DeleteProviderRefresh(ctx, &pb.DeleteProviderRefreshRequest{
		AllowMissing:   allowMissing(opts),
		Provider:       provider,
		CredentialKey:  credentialKey,
		WorkspaceScope: namedWorkspaceScope(workspace),
	})
	if err != nil {
		return nil, converter.FromGRPCError(err)
	}
	return &DeletionResult{Outcome: DeletionOutcome(resp.GetOutcome())}, nil
}

// checkMaterialSecretKeys refuses a MaterialSecrets key that SecretMaterialKeys
// does not list. The gateway refuses it too, but a gateway that predates
// MaterialSecrets drops the field and would configure the refresh without the
// secret material, so the SDK checks before sending.
func checkMaterialSecretKeys(config *RefreshConfig) error {
	keys := make([]string, 0, len(config.MaterialSecrets))
	for key := range config.MaterialSecrets {
		if !slices.Contains(config.SecretMaterialKeys, key) {
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return nil
	}
	slices.Sort(keys)
	return &StatusError{
		Code:    ErrorInvalidArgument,
		Message: "material_secrets keys must also be listed in secret_material_keys: " + strings.Join(keys, ", "),
	}
}
