// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"
	"net"
	"sync"
	"testing"

	dm "github.com/ai-openshell/sdk-go/proto/datamodelv1"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"
)

// mockSecretLifecycleServer records the Create, Get and Delete requests it
// receives.
type mockSecretLifecycleServer struct {
	pb.UnimplementedOpenShellServer
	mu      sync.Mutex
	create  *pb.CreateSecretRequest
	get     *pb.GetSecretRequest
	del     *pb.DeleteSecretRequest
	err     error
	outcome pb.DeletionOutcome
}

func (s *mockSecretLifecycleServer) CreateSecret(_ context.Context, req *pb.CreateSecretRequest) (*pb.SecretResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.create = proto.Clone(req).(*pb.CreateSecretRequest)
	if s.err != nil {
		return nil, s.err
	}
	return &pb.SecretResponse{Secret: &pb.Secret{
		Metadata: &dm.ObjectMeta{
			Id:              "secret-1",
			Name:            req.GetName(),
			Labels:          req.GetLabels(),
			ResourceVersion: 1,
			Workspace:       req.GetWorkspaceScope().GetWorkspace(),
		},
		Description: req.GetDescription(),
		RefreshUse:  req.GetRefreshUse(),
	}}, nil
}

func (s *mockSecretLifecycleServer) GetSecret(_ context.Context, req *pb.GetSecretRequest) (*pb.SecretResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.get = proto.Clone(req).(*pb.GetSecretRequest)
	if s.err != nil {
		return nil, s.err
	}
	return &pb.SecretResponse{Secret: &pb.Secret{
		Metadata: &dm.ObjectMeta{
			Id:              "secret-1",
			Name:            req.GetName(),
			ResourceVersion: 3,
			Workspace:       req.GetWorkspaceScope().GetWorkspace(),
		},
		Description: "shared OAuth client",
		RefreshUse:  &pb.SecretRefreshUse{AllowedEndpoints: []string{"https://idp.example/token"}},
	}}, nil
}

func (s *mockSecretLifecycleServer) DeleteSecret(_ context.Context, req *pb.DeleteSecretRequest) (*pb.DeleteSecretResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.del = proto.Clone(req).(*pb.DeleteSecretRequest)
	if s.err != nil {
		return nil, s.err
	}
	return &pb.DeleteSecretResponse{Outcome: s.outcome}, nil
}

func setupSecretLifecycleTest(t *testing.T, mock *mockSecretLifecycleServer) *secretClient {
	t.Helper()
	listener := bufconn.Listen(bufSize)
	server := grpc.NewServer()
	pb.RegisterOpenShellServer(server, mock)
	go func() { _ = server.Serve(listener) }()

	connection, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(_ context.Context, _ string) (net.Conn, error) {
			return listener.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = connection.Close()
		server.Stop()
	})
	return newSecretClient(connection)
}

func TestSecretCreate(t *testing.T) {
	mock := &mockSecretLifecycleServer{}
	client := setupSecretLifecycleTest(t, mock)

	result, err := client.Create(context.Background(), "team-a", &SecretCreate{
		Name:        "oauth-client",
		Description: "shared OAuth client",
		Value:       "s3cret",
		RefreshUse:  &SecretRefreshUse{AllowedEndpoints: []string{"https://idp.example/token"}},
		Labels:      map[string]string{"team": "platform"},
		RequestID:   "6f1c7f0e-4f2e-4b8a-9a55-0d4f1b8f0c11",
	})

	require.NoError(t, err)
	assert.Equal(t, "oauth-client", result.Name)
	assert.Equal(t, "team-a", result.Workspace)
	assert.Equal(t, uint64(1), result.ResourceVersion)
	assert.Equal(t, []string{"https://idp.example/token"}, result.RefreshUse.AllowedEndpoints)

	mock.mu.Lock()
	defer mock.mu.Unlock()
	req := mock.create
	require.NotNil(t, req)
	assert.Equal(t, "team-a", req.GetWorkspaceScope().GetWorkspace())
	assert.Equal(t, "oauth-client", req.GetName())
	assert.Equal(t, "shared OAuth client", req.GetDescription())
	assert.Equal(t, "s3cret", req.GetValue())
	assert.Equal(t, []string{"https://idp.example/token"}, req.GetRefreshUse().GetAllowedEndpoints())
	assert.Equal(t, map[string]string{"team": "platform"}, req.GetLabels())
	assert.Equal(t, "6f1c7f0e-4f2e-4b8a-9a55-0d4f1b8f0c11", req.GetRequestId())
}

func TestSecretCreateRevealOnlySendsNoRefreshUse(t *testing.T) {
	mock := &mockSecretLifecycleServer{}
	client := setupSecretLifecycleTest(t, mock)

	result, err := client.Create(context.Background(), "default", &SecretCreate{Name: "break-glass", Value: "v"})

	require.NoError(t, err)
	assert.Nil(t, result.RefreshUse)
	mock.mu.Lock()
	defer mock.mu.Unlock()
	assert.Nil(t, mock.create.GetRefreshUse())
}

func TestSecretCreateRejectsNil(t *testing.T) {
	client := setupSecretLifecycleTest(t, &mockSecretLifecycleServer{})

	_, err := client.Create(context.Background(), "default", nil)

	require.Error(t, err)
	assert.True(t, IsInvalidArgument(err))
}

func TestSecretGet(t *testing.T) {
	mock := &mockSecretLifecycleServer{}
	client := setupSecretLifecycleTest(t, mock)

	result, err := client.Get(context.Background(), "team-a", "oauth-client")

	require.NoError(t, err)
	assert.Equal(t, "secret-1", result.ID)
	assert.Equal(t, uint64(3), result.ResourceVersion)
	assert.Equal(t, "shared OAuth client", result.Description)
	mock.mu.Lock()
	defer mock.mu.Unlock()
	assert.Equal(t, "team-a", mock.get.GetWorkspaceScope().GetWorkspace())
	assert.Equal(t, "oauth-client", mock.get.GetName())
}

func TestSecretGetNotFound(t *testing.T) {
	client := setupSecretLifecycleTest(t, &mockSecretLifecycleServer{err: status.Error(codes.NotFound, "secret not found")})

	_, err := client.Get(context.Background(), "default", "missing")

	require.Error(t, err)
	assert.True(t, IsNotFound(err))
}

func TestSecretDelete(t *testing.T) {
	mock := &mockSecretLifecycleServer{outcome: pb.DeletionOutcome_DELETION_OUTCOME_COMPLETED}
	client := setupSecretLifecycleTest(t, mock)

	result, err := client.Delete(context.Background(), "team-a", "oauth-client")

	require.NoError(t, err)
	assert.Equal(t, DeletionCompleted, result.Outcome)
	mock.mu.Lock()
	defer mock.mu.Unlock()
	assert.Equal(t, "team-a", mock.del.GetWorkspaceScope().GetWorkspace())
	assert.Equal(t, "oauth-client", mock.del.GetName())
	assert.False(t, mock.del.GetAllowMissing())
}

func TestSecretDeleteAllowMissing(t *testing.T) {
	mock := &mockSecretLifecycleServer{outcome: pb.DeletionOutcome_DELETION_OUTCOME_ALREADY_ABSENT}
	client := setupSecretLifecycleTest(t, mock)

	result, err := client.Delete(context.Background(), "default", "gone", DeleteOptions{AllowMissing: true})

	require.NoError(t, err)
	assert.Equal(t, DeletionAlreadyAbsent, result.Outcome)
	mock.mu.Lock()
	defer mock.mu.Unlock()
	assert.True(t, mock.del.GetAllowMissing())
}

func TestSecretDeleteRefusedWhileReferenced(t *testing.T) {
	client := setupSecretLifecycleTest(t, &mockSecretLifecycleServer{
		err: status.Error(codes.FailedPrecondition, "secret is referenced by provider refresh"),
	})

	_, err := client.Delete(context.Background(), "default", "oauth-client")

	require.Error(t, err)
	// The SDK maps FailedPrecondition to ErrorConflict.
	assert.True(t, IsConflict(err))
}
