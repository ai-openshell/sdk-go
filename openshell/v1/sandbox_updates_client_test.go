// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"
	"net"
	"sync/atomic"
	"testing"

	internalgrpc "github.com/ai-openshell/sdk-go/openshell/v1/internal/grpc"
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	dm "github.com/ai-openshell/sdk-go/proto/datamodelv1"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
)

type mockSandboxUpdatesServer struct {
	pb.UnimplementedSandboxUpdatesServer
	update func(context.Context, *pb.UpdateSandboxRequest) (*pb.SandboxResponse, error)
}

func (s *mockSandboxUpdatesServer) UpdateSandbox(ctx context.Context, req *pb.UpdateSandboxRequest) (*pb.SandboxResponse, error) {
	return s.update(ctx, req)
}

func setupSandboxUpdatesTest(t *testing.T, mock *mockSandboxUpdatesServer) SandboxUpdatesInterface {
	t.Helper()
	listener := bufconn.Listen(bufSize)
	server := grpc.NewServer()
	pb.RegisterSandboxUpdatesServer(server, mock)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	opts, err := internalgrpc.ClientOptions(0, &types.RetryPolicy{MaxRetries: 2}, nil)
	require.NoError(t, err)
	opts = append(opts, grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}))
	conn, err := grpc.NewClient("passthrough:///bufconn", opts...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return newSandboxUpdatesClient(conn)
}

func TestNewClientSandboxUpdates(t *testing.T) {
	client, err := NewClient(Config{Address: "http://unused:1234"})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, client.Close()) })
	require.NotNil(t, client.SandboxUpdates())
}

func TestSandboxUpdatesUpdateSandbox(t *testing.T) {
	const id = "3c730c1e-f963-455b-a3e0-e231e6ddcc84"
	image := "registry.example.com/worker:v2"
	for _, tc := range []struct {
		name   string
		update SandboxUpdate
		want   *pb.UpdateSandboxRequest
	}{
		{
			name: "replace all fields",
			update: SandboxUpdate{
				ExpectedResourceVersion: 41, RequestID: id, Image: &image,
				Command:     []string{"/bin/worker", "--verbose"},
				Environment: map[string]string{"LOG_LEVEL": "debug"},
				Labels:      map[string]string{"tier": "worker"},
				Annotations: map[string]string{"owner": "team-a"},
			},
			want: &pb.UpdateSandboxRequest{
				ExpectedResourceVersion: 41, RequestId: id, Image: &image,
				Command:     &pb.SandboxCommandUpdate{Argv: []string{"/bin/worker", "--verbose"}},
				Environment: &pb.SandboxMapUpdate{Values: map[string]string{"LOG_LEVEL": "debug"}},
				Labels:      &pb.SandboxMapUpdate{Values: map[string]string{"tier": "worker"}},
				Annotations: &pb.SandboxMapUpdate{Values: map[string]string{"owner": "team-a"}},
			},
		},
		{
			name:   "omit collections and request ID",
			update: SandboxUpdate{ExpectedResourceVersion: 41, Image: &image},
			want:   &pb.UpdateSandboxRequest{ExpectedResourceVersion: 41, Image: &image},
		},
		{
			name: "clear collections and omit image",
			update: SandboxUpdate{
				ExpectedResourceVersion: 41, Command: []string{},
				Environment: map[string]string{}, Labels: map[string]string{}, Annotations: map[string]string{},
			},
			want: &pb.UpdateSandboxRequest{
				ExpectedResourceVersion: 41,
				Command:                 &pb.SandboxCommandUpdate{},
				Environment:             &pb.SandboxMapUpdate{},
				Labels:                  &pb.SandboxMapUpdate{},
				Annotations:             &pb.SandboxMapUpdate{},
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const workspace, name = "team-a", "worker"
			received := make(chan *pb.UpdateSandboxRequest, 1)
			client := setupSandboxUpdatesTest(t, &mockSandboxUpdatesServer{
				update: func(_ context.Context, req *pb.UpdateSandboxRequest) (*pb.SandboxResponse, error) {
					received <- req
					return &pb.SandboxResponse{Sandbox: &pb.Sandbox{
						Metadata: &dm.ObjectMeta{Id: "sb-id", Name: name, Workspace: workspace, ResourceVersion: 42},
						Spec:     &pb.SandboxSpec{Command: []string{"/bin/worker"}},
					}}, nil
				},
			})

			result, err := client.UpdateSandbox(t.Context(), workspace, name, tc.update)
			require.NoError(t, err)
			require.NotNil(t, result)
			assert.Equal(t, "sb-id", result.ID)
			assert.Equal(t, workspace, result.Workspace)
			assert.Equal(t, name, result.Name)
			assert.Equal(t, uint64(42), result.ResourceVersion)
			assert.Equal(t, []string{"/bin/worker"}, result.Spec.Command)
			tc.want.Name = name
			tc.want.WorkspaceScope = &dm.WorkspaceSelector{Selection: &dm.WorkspaceSelector_Workspace{Workspace: workspace}}
			select {
			case got := <-received:
				assert.True(t, proto.Equal(tc.want, got), "want %v, got %v", tc.want, got)
			default:
				t.Fatal("server did not receive UpdateSandbox")
			}
		})
	}
}

func TestSandboxUpdatesUpdateSandboxErrors(t *testing.T) {
	badRequest, err := status.New(codes.InvalidArgument, "expected resource version is required").WithDetails(&errdetails.BadRequest{
		FieldViolations: []*errdetails.BadRequest_FieldViolation{{Field: "expected_resource_version", Description: "must be nonzero"}},
	})
	require.NoError(t, err)

	for _, tc := range []struct {
		name   string
		status *status.Status
		code   ErrorCode
	}{
		{"invalid version", badRequest, ErrorInvalidArgument},
		{"denied workspace", status.New(codes.PermissionDenied, "workspace role required"), ErrorPermissionDenied},
		{"stale version", status.New(codes.Aborted, "stale resource version"), ErrorConflict},
		{"unavailable without mutation retry", status.New(codes.Unavailable, "gateway unavailable"), ErrorUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			client := setupSandboxUpdatesTest(t, &mockSandboxUpdatesServer{
				update: func(context.Context, *pb.UpdateSandboxRequest) (*pb.SandboxResponse, error) {
					attempts.Add(1)
					return nil, tc.status.Err()
				},
			})
			result, err := client.UpdateSandbox(t.Context(), "team-a", "worker", SandboxUpdate{})
			assert.Nil(t, result)
			var sdkErr *StatusError
			require.ErrorAs(t, err, &sdkErr)
			assert.Equal(t, tc.code, sdkErr.Code)
			assert.Equal(t, int32(tc.status.Code()), sdkErr.GRPCCode)
			assert.Equal(t, tc.status.Message(), sdkErr.Message)
			assert.Equal(t, int32(1), attempts.Load())
			if tc.code == ErrorInvalidArgument {
				assert.Equal(t, []FieldViolation{{Field: "expected_resource_version", Description: "must be nonzero"}}, sdkErr.FieldViolations)
			}
		})
	}
}

func TestSandboxUpdatesPassesCanceledContext(t *testing.T) {
	var attempts atomic.Int32
	client := setupSandboxUpdatesTest(t, &mockSandboxUpdatesServer{
		update: func(context.Context, *pb.UpdateSandboxRequest) (*pb.SandboxResponse, error) {
			attempts.Add(1)
			return &pb.SandboxResponse{}, nil
		},
	})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result, err := client.UpdateSandbox(ctx, "team-a", "worker", SandboxUpdate{ExpectedResourceVersion: 41, Command: []string{}})
	assert.Nil(t, result)
	var sdkErr *StatusError
	require.ErrorAs(t, err, &sdkErr)
	assert.Equal(t, ErrorCancelled, sdkErr.Code)
	assert.Zero(t, attempts.Load())
}
