// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"
	"math"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	internalgrpc "github.com/ai-openshell/sdk-go/openshell/v1/internal/grpc"
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	dm "github.com/ai-openshell/sdk-go/proto/datamodelv1"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/timestamppb"
)

type rootfsStagingServer struct {
	*mockSandboxServer
	begin func(context.Context, *pb.BeginRootfsTarStagingRequest) (*pb.BeginRootfsTarStagingResponse, error)
}

func (s *rootfsStagingServer) BeginRootfsTarStaging(ctx context.Context, req *pb.BeginRootfsTarStagingRequest) (*pb.BeginRootfsTarStagingResponse, error) {
	return s.begin(ctx, req)
}

func TestBeginRootfsTarStagingAndCreateSandbox(t *testing.T) {
	expiry := time.Date(2026, 12, 9, 12, 0, 0, 123456789, time.UTC)
	s := &rootfsStagingServer{
		mockSandboxServer: newMockSandboxServer(),
		begin: func(_ context.Context, _ *pb.BeginRootfsTarStagingRequest) (*pb.BeginRootfsTarStagingResponse, error) {
			return &pb.BeginRootfsTarStagingResponse{
				StagingToken:   "staging-token",
				UploadPath:     "/gateway/staging/request/rootfs.tar",
				MaxBytes:       math.MaxUint64,
				ExpirationTime: timestamppb.New(expiry),
			}, nil
		},
	}
	client, cleanup := setupSandboxTest(t, s)
	t.Cleanup(cleanup)

	var staging SandboxRootfsTarStagingInterface = client
	slot, err := staging.BeginRootfsTarStaging(t.Context(), "test-workspace", "rootfs.tar", 1024)
	require.NoError(t, err)
	require.Equal(t, &RootfsTarStaging{
		StagingToken: "staging-token",
		UploadPath:   "/gateway/staging/request/rootfs.tar",
		MaxBytes:     math.MaxUint64,
		ExpiresAt:    expiry,
	}, slot)

	_, err = client.Create(t.Context(), "test-workspace", "test-sandbox", &SandboxSpec{
		Template: &SandboxTemplate{
			DriverConfig: map[string]any{
				"vm": map[string]any{"rootfs_tar_staging_token": slot.StagingToken},
			},
		},
	})
	require.NoError(t, err)
	s.mu.Lock()
	defer s.mu.Unlock()
	require.NotNil(t, s.createRequest)
	assert.Equal(t, "test-workspace", s.createRequest.GetWorkspaceScope().GetWorkspace())
	assert.Equal(t, map[string]any{
		"vm": map[string]any{"rootfs_tar_staging_token": "staging-token"},
	}, s.createRequest.GetSpec().GetTemplate().GetDriverConfig().AsMap())
}

func TestBeginRootfsTarStagingForwardsRequest(t *testing.T) {
	requests := make(chan *pb.BeginRootfsTarStagingRequest, 1)
	server := &rootfsStagingServer{mockSandboxServer: newMockSandboxServer(), begin: func(_ context.Context, req *pb.BeginRootfsTarStagingRequest) (*pb.BeginRootfsTarStagingResponse, error) {
		requests <- req
		return &pb.BeginRootfsTarStagingResponse{}, nil
	}}
	client, cleanup := setupSandboxTest(t, server)
	t.Cleanup(cleanup)

	for _, tc := range []struct {
		name      string
		workspace string
		fileName  string
		size      uint64
	}{
		{"empty fields", "", "", 0},
		{"128 byte name and size at sample limit", "test-workspace", strings.Repeat("a", 124) + ".tar", 1024},
		{"129 byte name and size above sample limit", "test-workspace", strings.Repeat("a", 125) + ".tar", 1025},
		{"separators and maximum wire size", "test-workspace", "dir/rootfs.tar", math.MaxUint64},
	} {
		t.Run(tc.name, func(t *testing.T) {
			slot, err := client.BeginRootfsTarStaging(t.Context(), tc.workspace, tc.fileName, tc.size)
			require.NoError(t, err)
			assert.Equal(t, &RootfsTarStaging{}, slot)
			select {
			case req := <-requests:
				require.IsType(t, &dm.WorkspaceSelector_Workspace{}, req.GetWorkspaceScope().GetSelection())
				assert.Equal(t, tc.workspace, req.GetWorkspaceScope().GetWorkspace())
				assert.Equal(t, tc.fileName, req.GetFileName())
				assert.Equal(t, tc.size, req.GetSizeBytes())
			default:
				t.Fatal("gateway received no request")
			}
		})
	}
}

func TestBeginRootfsTarStagingErrorsDoNotReplay(t *testing.T) {
	for _, tc := range []struct {
		wire codes.Code
		sdk  ErrorCode
	}{
		{codes.InvalidArgument, ErrorInvalidArgument},
		{codes.Unauthenticated, ErrorUnauthenticated},
		{codes.PermissionDenied, ErrorPermissionDenied},
		{codes.NotFound, ErrorNotFound},
		{codes.FailedPrecondition, ErrorConflict},
		{codes.ResourceExhausted, ErrorUnavailable},
		{codes.Unavailable, ErrorUnavailable},
		{codes.Unimplemented, ErrorUnimplemented},
	} {
		t.Run(tc.wire.String(), func(t *testing.T) {
			var calls atomic.Int32
			rejection, err := status.New(tc.wire, "staging rejected").WithDetails(&errdetails.ErrorInfo{Reason: "STAGING_REJECTED"})
			require.NoError(t, err)
			server := &rootfsStagingServer{mockSandboxServer: newMockSandboxServer(), begin: func(context.Context, *pb.BeginRootfsTarStagingRequest) (*pb.BeginRootfsTarStagingResponse, error) {
				calls.Add(1)
				return nil, rejection.Err()
			}}
			opts, err := internalgrpc.ClientOptions(time.Second, &types.RetryPolicy{MaxRetries: 3, InitialWait: time.Millisecond}, nil)
			require.NoError(t, err)
			client, cleanup := setupSandboxTest(t, server, opts...)
			t.Cleanup(cleanup)

			slot, err := client.BeginRootfsTarStaging(t.Context(), "test-workspace", "rootfs.tar", 1024)
			assert.Nil(t, slot)
			var sdkErr *StatusError
			require.ErrorAs(t, err, &sdkErr)
			assert.Equal(t, tc.sdk, sdkErr.Code)
			assert.Equal(t, int32(tc.wire), sdkErr.GRPCCode)
			assert.Equal(t, "staging rejected", sdkErr.Message)
			require.NotNil(t, sdkErr.ErrorInfo)
			assert.Equal(t, "STAGING_REJECTED", sdkErr.ErrorInfo.Reason)
			assert.EqualValues(t, 1, calls.Load())
		})
	}
}

func TestBeginRootfsTarStagingContext(t *testing.T) {
	t.Run("default deadline", func(t *testing.T) {
		server := &rootfsStagingServer{mockSandboxServer: newMockSandboxServer(), begin: func(ctx context.Context, _ *pb.BeginRootfsTarStagingRequest) (*pb.BeginRootfsTarStagingResponse, error) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Second):
				return nil, status.Error(codes.Internal, "SDK did not apply the default deadline")
			}
		}}
		opts, err := internalgrpc.ClientOptions(50*time.Millisecond, nil, nil)
		require.NoError(t, err)
		client, cleanup := setupSandboxTest(t, server, opts...)
		t.Cleanup(cleanup)

		slot, err := client.BeginRootfsTarStaging(t.Context(), "test-workspace", "rootfs.tar", 1024)
		assert.Nil(t, slot)
		assert.True(t, IsDeadlineExceeded(err), "%v", err)
	})
	t.Run("in-flight cancellation", func(t *testing.T) {
		started, finished := make(chan struct{}), make(chan struct{})
		server := &rootfsStagingServer{mockSandboxServer: newMockSandboxServer(), begin: func(ctx context.Context, _ *pb.BeginRootfsTarStagingRequest) (*pb.BeginRootfsTarStagingResponse, error) {
			close(started)
			defer close(finished)
			<-ctx.Done()
			return nil, ctx.Err()
		}}
		client, cleanup := setupSandboxTest(t, server)
		t.Cleanup(cleanup)

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		done := make(chan error, 1)
		go func() {
			_, err := client.BeginRootfsTarStaging(ctx, "test-workspace", "rootfs.tar", 1024)
			done <- err
		}()
		select {
		case <-started:
			cancel()
		case <-ctx.Done():
			t.Fatal("staging RPC did not start")
		}
		select {
		case err := <-done:
			assert.True(t, IsCancelled(err), "%v", err)
		case <-time.After(time.Second):
			t.Fatal("staging RPC did not return after cancellation")
		}
		select {
		case <-finished:
		case <-time.After(time.Second):
			t.Fatal("gateway did not observe cancellation")
		}
	})
}
