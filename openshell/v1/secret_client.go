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

func (s *secretClient) List(workspace string, opts ...ListOptions) (*Pager[*Secret], error) {
	var options ListOptions
	if len(opts) > 0 {
		options = opts[0]
	}
	if workspace == "" || options.AllWorkspaces {
		return nil, &StatusError{Code: ErrorInvalidArgument, Message: "a named workspace is required"}
	}
	pageSize, err := listPageSize(opts)
	if err != nil {
		return nil, err
	}
	scope := namedWorkspaceScope(workspace)
	return newPager(options.PageToken, func(ctx context.Context, pageToken string) (*Page[*Secret], error) {
		resp, err := s.client.ListSecrets(ctx, &pb.ListSecretsRequest{
			WorkspaceScope: scope,
			PageSize:       pageSize,
			PageToken:      pageToken,
			LabelSelector:  options.LabelSelector,
		})
		if err != nil {
			return nil, converter.FromGRPCError(err)
		}
		secrets := make([]*Secret, 0, len(resp.GetSecrets()))
		for _, secret := range resp.GetSecrets() {
			secrets = append(secrets, converter.SecretFromProto(secret))
		}
		return &Page[*Secret]{Items: secrets, NextPageToken: resp.GetNextPageToken()}, nil
	}), nil
}

func (s *secretClient) ListAll(ctx context.Context, workspace string, opts ...ListOptions) ([]*Secret, error) {
	pager, err := s.List(workspace, opts...)
	if err != nil {
		return nil, err
	}
	return pager.All(ctx)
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
