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
)

type mockSecretServer struct {
	pb.UnimplementedOpenShellServer
	mu          sync.Mutex
	lastRequest *pb.UpdateSecretRequest
	updateErr   error
}

func (s *mockSecretServer) UpdateSecret(_ context.Context, request *pb.UpdateSecretRequest) (*pb.SecretResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastRequest = request
	if s.updateErr != nil {
		return nil, s.updateErr
	}
	return &pb.SecretResponse{Secret: &pb.Secret{
		Metadata: &dm.ObjectMeta{
			Id:              "secret-1",
			Name:            request.GetName(),
			Labels:          request.GetLabels().GetLabels(),
			ResourceVersion: request.GetExpectedResourceVersion() + 1,
			Workspace:       request.GetWorkspaceScope().GetWorkspace(),
		},
		Description: request.GetDescription(),
	}}, nil
}

func setupSecretTest(t *testing.T, mock *mockSecretServer) (*secretClient, func()) {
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

	return newSecretClient(connection), func() {
		_ = connection.Close()
		server.Stop()
	}
}

func TestSecretUpdate(t *testing.T) {
	mock := &mockSecretServer{}
	client, cleanup := setupSecretTest(t, mock)
	defer cleanup()

	value := "new-value"
	description := "rotated"
	version := uint64(4)
	result, err := client.Update(context.Background(), "default", "api-key", &SecretUpdate{
		Value:                   &value,
		Description:             &description,
		Labels:                  map[string]string{"environment": "production"},
		ExpectedResourceVersion: &version,
		RequestID:               "934a7e0d-d9ba-4c7e-b606-e2e686768093",
	})

	require.NoError(t, err)
	require.NotNil(t, result)
	assert.Equal(t, "secret-1", result.ID)
	assert.Equal(t, "api-key", result.Name)
	assert.Equal(t, "default", result.Workspace)
	assert.Equal(t, uint64(5), result.ResourceVersion)
	assert.Equal(t, "rotated", result.Description)
	assert.Equal(t, map[string]string{"environment": "production"}, result.Labels)

	mock.mu.Lock()
	request := mock.lastRequest
	mock.mu.Unlock()
	require.NotNil(t, request)
	assert.Equal(t, "default", request.GetWorkspaceScope().GetWorkspace())
	assert.Equal(t, "api-key", request.GetName())
	require.NotNil(t, request.Value)
	assert.Equal(t, "new-value", *request.Value)
	require.NotNil(t, request.Description)
	assert.Equal(t, "rotated", *request.Description)
	require.NotNil(t, request.Labels)
	assert.Equal(t, map[string]string{"environment": "production"}, request.Labels.Labels)
	require.NotNil(t, request.ExpectedResourceVersion)
	assert.Equal(t, uint64(4), *request.ExpectedResourceVersion)
	assert.Equal(t, "934a7e0d-d9ba-4c7e-b606-e2e686768093", request.GetRequestId())
}

func TestSecretUpdatePreservesAbsentFields(t *testing.T) {
	mock := &mockSecretServer{}
	client, cleanup := setupSecretTest(t, mock)
	defer cleanup()

	_, err := client.Update(context.Background(), "default", "api-key", &SecretUpdate{})
	require.NoError(t, err)

	mock.mu.Lock()
	request := mock.lastRequest
	mock.mu.Unlock()
	assert.Nil(t, request.Value)
	assert.Nil(t, request.Description)
	assert.Nil(t, request.Labels)
	assert.Nil(t, request.ExpectedResourceVersion)
}

func TestSecretUpdateRejectsNilUpdate(t *testing.T) {
	mock := &mockSecretServer{}
	client, cleanup := setupSecretTest(t, mock)
	defer cleanup()

	result, err := client.Update(context.Background(), "default", "api-key", nil)

	assert.Nil(t, result)
	require.Error(t, err)
	assert.True(t, IsInvalidArgument(err))
}

func TestSecretUpdateConvertsGRPCError(t *testing.T) {
	mock := &mockSecretServer{updateErr: status.Error(codes.NotFound, "secret not found")}
	client, cleanup := setupSecretTest(t, mock)
	defer cleanup()

	result, err := client.Update(context.Background(), "default", "missing", &SecretUpdate{})

	assert.Nil(t, result)
	require.Error(t, err)
	assert.True(t, IsNotFound(err))
}
