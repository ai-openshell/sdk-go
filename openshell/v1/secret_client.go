// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"

	"github.com/ai-openshell/sdk-go/openshell/v1/internal/converter"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	"google.golang.org/grpc"
)

type secretClient struct {
	client pb.OpenShellClient
}

func newSecretClient(conn grpc.ClientConnInterface) *secretClient {
	return &secretClient{client: pb.NewOpenShellClient(conn)}
}

func (s *secretClient) Create(ctx context.Context, workspace string, secret *SecretCreate) (*Secret, error) {
	if secret == nil {
		return nil, &StatusError{Code: ErrorInvalidArgument, Message: "secret must not be nil"}
	}

	request := converter.SecretCreateToProto(secret)
	request.WorkspaceScope = namedWorkspaceScope(workspace)
	response, err := s.client.CreateSecret(ctx, request)
	if err != nil {
		return nil, converter.FromGRPCError(err)
	}
	return converter.SecretFromProto(response.GetSecret()), nil
}

func (s *secretClient) Get(ctx context.Context, workspace, name string) (*Secret, error) {
	response, err := s.client.GetSecret(ctx, &pb.GetSecretRequest{
		WorkspaceScope: namedWorkspaceScope(workspace),
		Name:           name,
	})
	if err != nil {
		return nil, converter.FromGRPCError(err)
	}
	return converter.SecretFromProto(response.GetSecret()), nil
}

func (s *secretClient) Delete(ctx context.Context, workspace, name string, opts ...DeleteOptions) (*DeletionResult, error) {
	response, err := s.client.DeleteSecret(ctx, &pb.DeleteSecretRequest{
		WorkspaceScope: namedWorkspaceScope(workspace),
		Name:           name,
		AllowMissing:   allowMissing(opts),
	})
	if err != nil {
		return nil, converter.FromGRPCError(err)
	}
	return &DeletionResult{Outcome: DeletionOutcome(response.GetOutcome())}, nil
}

func (s *secretClient) Update(ctx context.Context, workspace, name string, update *SecretUpdate) (*Secret, error) {
	if update == nil {
		return nil, &StatusError{Code: ErrorInvalidArgument, Message: "secret update must not be nil"}
	}

	request := converter.SecretUpdateToProto(update)
	request.WorkspaceScope = namedWorkspaceScope(workspace)
	request.Name = name
	response, err := s.client.UpdateSecret(ctx, request)
	if err != nil {
		return nil, converter.FromGRPCError(err)
	}
	return converter.SecretFromProto(response.GetSecret()), nil
}
