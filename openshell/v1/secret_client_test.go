// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"
	"net"
	"sync/atomic"
	"testing"
	"time"

	internalgrpc "github.com/ai-openshell/sdk-go/openshell/v1/internal/grpc"
	"github.com/ai-openshell/sdk-go/openshell/v1/types"

	dm "github.com/ai-openshell/sdk-go/proto/datamodelv1"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type listSecretsServer struct {
	pb.UnimplementedOpenShellServer
	list func(*pb.ListSecretsRequest) (*pb.ListSecretsResponse, error)
}

func (s *listSecretsServer) ListSecrets(_ context.Context, req *pb.ListSecretsRequest) (*pb.ListSecretsResponse, error) {
	return s.list(req)
}

func setupListSecretsTest(t *testing.T, mock *listSecretsServer, options ...grpc.DialOption) SecretInterface {
	t.Helper()
	listener := bufconn.Listen(bufSize)
	server := grpc.NewServer()
	pb.RegisterOpenShellServer(server, mock)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	options = append(options,
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDisableRetry(),
	)
	conn, err := grpc.NewClient("passthrough:///bufconn", options...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return newSecretClient(conn)
}

func TestListSecretsContinuesAfterEmptyPage(t *testing.T) {
	const (
		workspace = "team-a"
		selector  = "env=dev, team=platform"
		resume    = "opaque/resume+start="
		next      = "opaque/resume+next="
	)
	requests := make(chan *pb.ListSecretsRequest, 2)
	client := setupListSecretsTest(t, &listSecretsServer{list: func(req *pb.ListSecretsRequest) (*pb.ListSecretsResponse, error) {
		select {
		case requests <- req:
		default:
			return nil, status.Error(codes.Internal, "unexpected extra request")
		}
		switch req.GetPageToken() {
		case resume:
			return &pb.ListSecretsResponse{NextPageToken: next}, nil
		case next:
			return &pb.ListSecretsResponse{Secrets: []*pb.Secret{{
				Metadata: &dm.ObjectMeta{Name: "test-secret", Workspace: workspace, Labels: map[string]string{"env": "dev"}},
			}}}, nil
		default:
			return nil, status.Error(codes.InvalidArgument, "unexpected token")
		}
	}})

	pager, err := client.List(workspace, ListOptions{PageSize: 1, PageToken: resume, LabelSelector: selector})
	require.NoError(t, err)
	require.Empty(t, requests)
	first, err := pager.NextPage(t.Context())
	require.NoError(t, err)
	assert.Empty(t, first.Items)
	assert.Equal(t, next, first.NextPageToken)

	items, err := pager.All(t.Context())
	require.NoError(t, err)
	require.Len(t, items, 1)
	assert.Equal(t, "test-secret", items[0].Name)
	assert.Equal(t, workspace, items[0].Workspace)
	assert.Equal(t, map[string]string{"env": "dev"}, items[0].Labels)

	require.Len(t, requests, 2)
	for _, token := range []string{resume, next} {
		req := <-requests
		assert.IsType(t, &dm.WorkspaceSelector_Workspace{}, req.GetWorkspaceScope().GetSelection())
		assert.Equal(t, workspace, req.GetWorkspaceScope().GetWorkspace())
		assert.Equal(t, selector, req.GetLabelSelector())
		assert.Equal(t, int32(1), req.GetPageSize())
		assert.Equal(t, token, req.GetPageToken())
	}
}

func TestListSecretsRejectsInvalidOptions(t *testing.T) {
	// Invalid options must fail before the pager or a transport is needed.
	client := &secretClient{}
	for _, tc := range []struct {
		name      string
		workspace string
		options   ListOptions
	}{
		{name: "empty workspace"},
		{name: "all workspaces", workspace: "default", options: ListOptions{AllWorkspaces: true}},
		{name: "negative page size", workspace: "default", options: ListOptions{PageSize: -1}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pager, err := client.List(tc.workspace, tc.options)
			assert.Nil(t, pager)
			assert.True(t, IsInvalidArgument(err), "%v", err)
		})
	}
}

func TestListAllSecretsConvertsGatewayErrors(t *testing.T) {
	for _, tc := range []struct {
		code codes.Code
		want ErrorCode
	}{
		{codes.PermissionDenied, ErrorPermissionDenied},
		{codes.Unauthenticated, ErrorUnauthenticated},
		{codes.InvalidArgument, ErrorInvalidArgument},
		{codes.Unimplemented, ErrorUnimplemented},
	} {
		t.Run(tc.code.String(), func(t *testing.T) {
			client := setupListSecretsTest(t, &listSecretsServer{list: func(req *pb.ListSecretsRequest) (*pb.ListSecretsResponse, error) {
				assert.Zero(t, req.GetPageSize())
				return nil, status.Error(tc.code, "synthetic gateway error")
			}})
			items, err := client.ListAll(t.Context(), "team-a")
			assert.Nil(t, items)
			var statusErr *StatusError
			require.ErrorAs(t, err, &statusErr)
			assert.Equal(t, tc.want, statusErr.Code)
		})
	}
}

func TestListSecretsRetriesUnavailable(t *testing.T) {
	options, err := internalgrpc.ClientOptions(0, &types.RetryPolicy{
		MaxRetries:  1,
		InitialWait: time.Millisecond,
	}, nil)
	require.NoError(t, err)

	var calls atomic.Int32
	client := setupListSecretsTest(t, &listSecretsServer{list: func(_ *pb.ListSecretsRequest) (*pb.ListSecretsResponse, error) {
		if calls.Add(1) == 1 {
			return nil, status.Error(codes.Unavailable, "temporary gateway failure")
		}
		return &pb.ListSecretsResponse{}, nil
	}}, options...)
	items, err := client.ListAll(t.Context(), "team-a")
	require.NoError(t, err)
	assert.Empty(t, items)
	assert.Equal(t, int32(2), calls.Load())
}
