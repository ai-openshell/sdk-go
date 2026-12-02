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
