// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"

	"github.com/ai-openshell/sdk-go/openshell/v1/internal/converter"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	"google.golang.org/grpc"
)

type sandboxUpdatesClient struct {
	client pb.SandboxUpdatesClient
}

func newSandboxUpdatesClient(conn grpc.ClientConnInterface) *sandboxUpdatesClient {
	return &sandboxUpdatesClient{client: pb.NewSandboxUpdatesClient(conn)}
}

func (c *sandboxUpdatesClient) UpdateSandbox(ctx context.Context, workspace, name string, update SandboxUpdate) (*Sandbox, error) {
	req := converter.SandboxUpdateToProto(update)
	req.WorkspaceScope = namedWorkspaceScope(workspace)
	req.Name = name

	resp, err := c.client.UpdateSandbox(ctx, req)
	if err != nil {
		return nil, converter.FromGRPCError(err)
	}
	return converter.SandboxFromProto(resp.GetSandbox()), nil
}
