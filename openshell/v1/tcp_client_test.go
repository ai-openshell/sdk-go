// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

// --- Mock server for TCP forwarding ---

// mockTCPServer implements the ForwardTcp bidi stream. It records the init
// frame and echoes every data frame back to the client.
type mockTCPServer struct {
	pb.UnimplementedOpenShellServer
	mu       sync.Mutex
	lastInit *pb.TcpForwardInit
	err      error // if non-nil, return this error immediately on stream open
	block    bool  // if true, read nothing after the init frame
}

func newMockTCPServer() *mockTCPServer {
	return &mockTCPServer{}
}

func (s *mockTCPServer) ForwardTcp(stream grpc.BidiStreamingServer[pb.TcpForwardFrame, pb.TcpForwardFrame]) error { //nolint:revive // proto-generated method name
	s.mu.Lock()
	earlyErr := s.err
	block := s.block
	s.mu.Unlock()
	if earlyErr != nil {
		return earlyErr
	}

	// First frame must be init.
	frame, err := stream.Recv()
	if err != nil {
		return err
	}
	init := frame.GetInit()
	if init == nil {
		return status.Errorf(codes.InvalidArgument, "first frame must be init")
	}

	s.mu.Lock()
	s.lastInit = init
	s.mu.Unlock()

	if block {
		<-stream.Context().Done()
		return stream.Context().Err()
	}

	// Echo loop: every data frame is sent back verbatim.
	for {
		frame, err = stream.Recv()
		if err != nil {
			return err
		}
		data := frame.GetData()
		if data == nil {
			continue
		}
		if err := stream.Send(&pb.TcpForwardFrame{
			Payload: &pb.TcpForwardFrame_Data{Data: data},
		}); err != nil {
			return err
		}
	}
}

// --- Test setup ---

func setupTCPTest(t *testing.T, mock pb.OpenShellServer) (*tcpClient, func()) {
	t.Helper()
	return setupTCPTestWithResolver(t, mock, &stubSandboxResolver{})
}

func setupTCPTestWithResolver(t *testing.T, mock pb.OpenShellServer, resolver SandboxInterface) (*tcpClient, func()) {
	t.Helper()
	lis := bufconn.Listen(bufSize)
	srv := grpc.NewServer(grpc.MaxRecvMsgSize(1 << 20))
	pb.RegisterOpenShellServer(srv, mock)
	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(_ context.Context, _ string) (net.Conn, error) {
			return lis.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)

	return newTCPClient(conn, resolver, nil), func() {
		_ = conn.Close()
		srv.Stop()
	}
}

// --- Tests ---

func TestTCPForward_InitFrame(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	rwc, err := client.Forward(context.Background(), "default", "my-sandbox", 8080)
	require.NoError(t, err)
	require.NotNil(t, rwc)
	defer func() { _ = rwc.Close() }()

	// Write something to trigger the init frame to be sent (init is sent
	// on Forward, before any Write — but we need a brief moment for the
	// server to process it).
	_, err = rwc.Write([]byte("ping"))
	require.NoError(t, err)

	// Read back the echo.
	buf := make([]byte, 64)
	n, err := rwc.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, "ping", string(buf[:n]))

	// Verify the init frame the server received.
	mock.mu.Lock()
	init := mock.lastInit
	mock.mu.Unlock()

	require.NotNil(t, init)
	assert.Equal(t, "my-sandbox", init.GetSandbox())
	assert.Empty(t, init.GetServiceId(), "service_id should be empty per FR-007a")
	assert.Empty(t, init.GetAuthorizationToken())

	tcp := init.GetTcp()
	require.NotNil(t, tcp, "target should be TcpRelayTarget")
	assert.Equal(t, "127.0.0.1", tcp.GetHost())
	assert.Equal(t, uint32(8080), tcp.GetPort())
}

func TestTCPForward_ReadWrite(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	rwc, err := client.Forward(context.Background(), "default", "test-sandbox", 3000)
	require.NoError(t, err)
	defer func() { _ = rwc.Close() }()

	// Write data and read the echo back.
	payload := []byte("hello, sandbox!")
	_, err = rwc.Write(payload)
	require.NoError(t, err)

	buf := make([]byte, 64)
	n, err := rwc.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, payload, buf[:n])

	// Second round-trip.
	_, err = rwc.Write([]byte("round2"))
	require.NoError(t, err)

	n, err = rwc.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, "round2", string(buf[:n]))
}

func TestTCPForward_Close(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	rwc, err := client.Forward(context.Background(), "default", "my-sandbox", 5432)
	require.NoError(t, err)

	err = rwc.Close()
	require.NoError(t, err)

	// Subsequent writes should fail.
	_, err = rwc.Write([]byte("should fail"))
	assert.Error(t, err)

	// Subsequent reads should also fail.
	buf := make([]byte, 64)
	_, err = rwc.Read(buf)
	assert.Error(t, err)
}

func TestTCPForward_PartialRead(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	rwc, err := client.Forward(context.Background(), "default", "my-sandbox", 8080)
	require.NoError(t, err)
	defer func() { _ = rwc.Close() }()

	// Write a payload larger than the read buffer.
	payload := []byte("abcdefghijklmnopqrstuvwxyz")
	_, err = rwc.Write(payload)
	require.NoError(t, err)

	// Read with a small buffer — should get partial data and buffer the rest.
	var collected []byte
	buf := make([]byte, 10)
	for len(collected) < len(payload) {
		n, readErr := rwc.Read(buf)
		require.NoError(t, readErr)
		collected = append(collected, buf[:n]...)
	}
	assert.Equal(t, payload, collected)
}

func TestTCPForward_WriteAboveMessageLimit(t *testing.T) {
	client, cleanup := setupTCPTest(t, newMockTCPServer())
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rwc, err := client.Forward(ctx, "default", "my-sandbox", 8080)
	require.NoError(t, err)
	defer func() { _ = rwc.Close() }()

	payload := bytes.Repeat([]byte("0123456789"), 300_000)
	n, err := rwc.Write(payload)
	require.NoError(t, err)
	require.Equal(t, len(payload), n)

	echo := make([]byte, len(payload))
	_, err = io.ReadFull(rwc, echo)
	require.NoError(t, err)
	require.True(t, bytes.Equal(payload, echo))
}

func TestTCPForward_CloseReleasesBlockedWrite(t *testing.T) {
	mock := newMockTCPServer()
	mock.block = true
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	rwc, err := client.Forward(ctx, "default", "my-sandbox", 8080)
	require.NoError(t, err)
	wrote := make(chan error, 1)
	go func() {
		_, writeErr := rwc.Write(make([]byte, 3*maxWriteChunk))
		wrote <- writeErr
	}()
	sendMu := &rwc.(*tcpForwardConn).sendMu
	require.Eventually(t, func() bool {
		free := sendMu.TryLock()
		if free {
			sendMu.Unlock()
		}
		return !free
	}, 5*time.Second, time.Millisecond, "Write never started")

	require.NoError(t, rwc.Close())
	require.NoError(t, ctx.Err(), "Close waited for the context to end")
	require.Error(t, <-wrote)
}

func TestTCPForward_ConcurrentReadWrite(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	rwc, err := client.Forward(context.Background(), "default", "my-sandbox", 8080)
	require.NoError(t, err)
	defer func() { _ = rwc.Close() }()

	const iterations = 50
	var wg sync.WaitGroup
	errCh := make(chan error, 2)
	wg.Add(2)

	go func() {
		defer wg.Done()
		for range iterations {
			_, writeErr := rwc.Write([]byte("ping"))
			if writeErr != nil {
				errCh <- writeErr
				return
			}
		}
	}()

	go func() {
		defer wg.Done()
		buf := make([]byte, 64)
		for range iterations {
			_, readErr := rwc.Read(buf)
			if readErr != nil {
				errCh <- readErr
				return
			}
		}
	}()

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent goroutine failed: %v", err)
	}
}

func TestTCPForward_PortValidation(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	tests := []struct {
		name string
		port uint32
	}{
		{"port zero", 0},
		{"port too high", 65536},
		{"port way too high", 100000},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rwc, err := client.Forward(context.Background(), "default", "my-sandbox", tt.port)
			assert.Nil(t, rwc)
			require.Error(t, err)
			assert.True(t, IsInvalidArgument(err), "expected InvalidArgument, got: %v", err)
		})
	}

	// Valid boundary ports should not get client-side rejection.
	for _, port := range []uint32{1, 65535} {
		rwc, err := client.Forward(context.Background(), "default", "my-sandbox", port)
		require.NoError(t, err, "port %d should be valid", port)
		require.NotNil(t, rwc)
		_ = rwc.Close()
	}
}

func TestTCPForward_ContextCancellation(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	rwc, err := client.Forward(ctx, "default", "my-sandbox", 8080)
	require.NoError(t, err)
	require.NotNil(t, rwc)

	// Cancel the context.
	cancel()

	// Reads should return an error (context cancelled propagates through the gRPC stream).
	buf := make([]byte, 64)
	_, err = rwc.Read(buf)
	assert.Error(t, err)

	// Writes should also fail after context cancellation.
	_, err = rwc.Write([]byte("should fail"))
	assert.Error(t, err)
}

func TestTCPForward_CancelWithFullQueueIsNotEOF(t *testing.T) {
	client, cleanup := setupTCPTest(t, newMockTCPServer())
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rwc, err := client.Forward(ctx, "default", "my-sandbox", 8080)
	require.NoError(t, err)
	defer func() { _ = rwc.Close() }()

	// Queue more echoed frames than dataCh holds, so readLoop has to wait.
	queue := rwc.(*tcpForwardConn).dataCh
	for range 2 * cap(queue) {
		_, err = rwc.Write([]byte("x"))
		require.NoError(t, err)
	}
	require.Eventually(t, func() bool { return len(queue) == cap(queue) }, 5*time.Second, time.Millisecond)
	cancel()

	data, err := io.ReadAll(rwc)
	assert.Less(t, len(data), 2*cap(queue))
	assert.True(t, IsCancelled(err), "truncated read must report the cancellation, got: %v", err)
}

func TestTCPForward_WithServiceID(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	rwc, err := client.Forward(context.Background(), "default", "my-sandbox", 8080, WithForwardServiceID("audit-svc"))
	require.NoError(t, err)
	require.NotNil(t, rwc)
	defer func() { _ = rwc.Close() }()

	// Trigger a round-trip so the server has processed the init frame.
	_, err = rwc.Write([]byte("ping"))
	require.NoError(t, err)
	buf := make([]byte, 64)
	_, err = rwc.Read(buf)
	require.NoError(t, err)

	mock.mu.Lock()
	init := mock.lastInit
	mock.mu.Unlock()

	require.NotNil(t, init)
	assert.Equal(t, "audit-svc", init.GetServiceId())
	assert.Equal(t, "my-sandbox", init.GetSandbox())
}

func TestTCPForward_WithoutOptions_BackwardCompat(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	rwc, err := client.Forward(context.Background(), "default", "my-sandbox", 8080)
	require.NoError(t, err)
	require.NotNil(t, rwc)
	defer func() { _ = rwc.Close() }()

	_, err = rwc.Write([]byte("ping"))
	require.NoError(t, err)
	buf := make([]byte, 64)
	_, err = rwc.Read(buf)
	require.NoError(t, err)

	mock.mu.Lock()
	init := mock.lastInit
	mock.mu.Unlock()

	require.NotNil(t, init)
	assert.Empty(t, init.GetServiceId(), "service_id should be empty when no option provided")
}

func TestTCPForward_ServerError(t *testing.T) {
	mock := newMockTCPServer()
	mock.err = status.Errorf(codes.Unavailable, "server unavailable")
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	rwc, err := client.Forward(context.Background(), "default", "my-sandbox", 8080)

	// The stream opens successfully (gRPC bidi streams don't fail on open),
	// but the first write or read should surface the server error.
	if err != nil {
		// When Send(initFrame) races with the server returning the error,
		// the client may get the server status or a transport-level error.
		assert.Nil(t, rwc)
		require.Error(t, err)
		return
	}

	// If stream opened, the error surfaces on Read (the server returns it
	// immediately, which closes the recv side).
	require.NotNil(t, rwc)
	defer func() { _ = rwc.Close() }()

	buf := make([]byte, 64)
	_, err = rwc.Read(buf)
	assert.Error(t, err)
}

// --- Name-to-ID resolution tests ---

func TestTCPForward_UsesName(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	rwc, err := client.Forward(context.Background(), "default", "my-sandbox", 8080)
	require.NoError(t, err)
	require.NotNil(t, rwc)
	defer func() { _ = rwc.Close() }()

	// Trigger a round-trip so the server has processed the init frame.
	_, err = rwc.Write([]byte("ping"))
	require.NoError(t, err)
	buf := make([]byte, 64)
	_, err = rwc.Read(buf)
	require.NoError(t, err)

	mock.mu.Lock()
	init := mock.lastInit
	mock.mu.Unlock()

	require.NotNil(t, init)
	// stubSandboxResolver returns ID "sb-<name>" — verify the proto has the resolved ID, not the name
	assert.Equal(t, "my-sandbox", init.GetSandbox())
}

func TestTCPForward_ResolutionError(t *testing.T) {
	mock := newMockTCPServer()
	lis := bufconn.Listen(bufSize)
	srv := grpc.NewServer()
	pb.RegisterOpenShellServer(srv, mock)
	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(_ context.Context, _ string) (net.Conn, error) {
			return lis.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	defer func() {
		_ = conn.Close()
		srv.Stop()
	}()

	resolver := &stubSandboxResolver{
		getErr: &StatusError{Code: ErrorNotFound, Message: "sandbox not found"},
	}
	client := newTCPClient(conn, resolver, nil)

	rwc, err := client.Forward(context.Background(), "default", "nonexistent", 8080)
	assert.Nil(t, rwc)
	require.Error(t, err)
	assert.True(t, IsNotFound(err))
}

func TestTCPForward_EmptySandboxName(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	rwc, err := client.Forward(context.Background(), "default", "", 8080)
	assert.Nil(t, rwc)
	require.Error(t, err)
	assert.True(t, IsInvalidArgument(err))
}

// --- Listen tests ---

func TestTCPListen_ReturnsValidListener(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)
	require.NotNil(t, ln)
	defer func() { _ = ln.Close() }()

	// Addr should return a non-nil TCP address with a non-zero port.
	addr := ln.Addr()
	require.NotNil(t, addr)
	tcpAddr, ok := addr.(*net.TCPAddr)
	require.True(t, ok, "expected *net.TCPAddr, got %T", addr)
	assert.NotZero(t, tcpAddr.Port, "OS-assigned port should be non-zero")
}

func TestTCPListen_ConcurrentConnections(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)
	require.NotNil(t, ln)
	defer func() { _ = ln.Close() }()

	const numConns = 10
	var wg sync.WaitGroup
	errCh := make(chan error, numConns)

	// Dial numConns goroutines, each independently writes and reads.
	for i := range numConns {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()

			conn, dialErr := net.Dial("tcp", ln.Addr().String())
			if dialErr != nil {
				errCh <- fmt.Errorf("dial %d: %w", idx, dialErr)
				return
			}
			defer func() { _ = conn.Close() }()

			payload := []byte(fmt.Sprintf("msg-%d", idx))
			_, writeErr := conn.Write(payload)
			if writeErr != nil {
				errCh <- fmt.Errorf("write %d: %w", idx, writeErr)
				return
			}

			buf := make([]byte, 256)
			n, readErr := conn.Read(buf)
			if readErr != nil {
				errCh <- fmt.Errorf("read %d: %w", idx, readErr)
				return
			}

			if string(buf[:n]) != string(payload) {
				errCh <- fmt.Errorf("conn %d: expected %q, got %q", idx, payload, buf[:n])
			}
		}(i)
	}

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Errorf("concurrent connection error: %v", err)
	}
}

func TestTCPListen_EphemeralPort(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	// localPort=0 → OS assigns an ephemeral port.
	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)
	require.NotNil(t, ln)
	defer func() { _ = ln.Close() }()

	// Addr() should expose the assigned port.
	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	require.True(t, ok)
	assert.NotZero(t, tcpAddr.Port, "OS-assigned port should be non-zero")

	// Verify a connection through the ephemeral port actually works.
	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	payload := []byte("ephemeral-test")
	_, err = conn.Write(payload)
	require.NoError(t, err)

	buf := make([]byte, 256)
	n, err := conn.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, payload, buf[:n])
}

func TestTCPListen_EmptySandboxName(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "", 8080, 0)
	assert.Nil(t, ln)
	require.Error(t, err)
	assert.True(t, IsInvalidArgument(err))
}

func TestTCPListen_BidirectionalDataFlow(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)
	require.NotNil(t, ln)
	defer func() { _ = ln.Close() }()

	// Connect to the listener's local address.
	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	// Write data through the local connection → tunnel → mock echo → back.
	payload := []byte("hello through the tunnel")
	_, err = conn.Write(payload)
	require.NoError(t, err)

	// Read the echoed data back.
	buf := make([]byte, 256)
	n, err := conn.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, payload, buf[:n])

	// Second round-trip to confirm bidirectionality.
	payload2 := []byte("round two")
	_, err = conn.Write(payload2)
	require.NoError(t, err)

	n, err = conn.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, payload2, buf[:n])
}

func TestTCPListen_InvalidRemotePort(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	tests := []struct {
		name string
		port uint32
	}{
		{"port zero", 0},
		{"port too high", 65536},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ln, err := client.Listen(context.Background(), "default", "my-sandbox", tt.port, 0)
			assert.Nil(t, ln)
			require.Error(t, err)
			assert.True(t, IsInvalidArgument(err), "expected InvalidArgument, got: %v", err)
		})
	}
}

// --- Graceful shutdown tests ---

func TestTCPListen_CloseTerminatesConnections(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)

	const numConns = 3
	conns := make([]net.Conn, numConns)

	// Establish 3 connections.
	for i := range numConns {
		conns[i], err = net.Dial("tcp", ln.Addr().String())
		require.NoError(t, err)

		// Verify data flows before shutdown.
		_, err = conns[i].Write([]byte("pre-close"))
		require.NoError(t, err)
		buf := make([]byte, 256)
		_, err = conns[i].Read(buf)
		require.NoError(t, err)
	}

	// Close the listener. Per SC-003, this should complete within 5 seconds.
	closeDone := make(chan error, 1)
	go func() {
		closeDone <- ln.Close()
	}()

	select {
	case closeErr := <-closeDone:
		assert.NoError(t, closeErr)
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not complete within 5 seconds")
	}

	// All connections should now return errors on read.
	for i, conn := range conns {
		buf := make([]byte, 64)
		_, readErr := conn.Read(buf)
		assert.Error(t, readErr, "connection %d should be closed after listener.Close()", i)
		_ = conn.Close()
	}
}

func TestTCPListen_ContextCancellation(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	ctx, cancel := context.WithCancel(context.Background())
	ln, err := client.Listen(ctx, "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)
	require.NotNil(t, ln)

	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)

	// Verify data flows before cancellation.
	_, err = conn.Write([]byte("before-cancel"))
	require.NoError(t, err)
	buf := make([]byte, 256)
	_, err = conn.Read(buf)
	require.NoError(t, err)

	// Cancel the context — should trigger listener close.
	cancel()

	// The connection should eventually fail.
	// Give the context-watcher goroutine a moment to close the listener.
	time.Sleep(50 * time.Millisecond)

	_, err = conn.Write([]byte("after-cancel"))
	if err == nil {
		// Write may succeed if buffered, but Read should fail.
		buf = make([]byte, 64)
		_, err = conn.Read(buf)
	}
	assert.Error(t, err, "connection should fail after context cancellation")
	_ = conn.Close()
}

func TestTCPListen_CloseIsIdempotent(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)

	// Close the listener immediately.
	err = ln.Close()
	require.NoError(t, err)

	assert.NoError(t, ln.Close())
}

// --- Custom bind address tests ---

func TestTCPListen_WithBindAddress(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	// Verify WithBindAddress is accepted and the listener binds to the
	// specified address. We use 127.0.0.1 explicitly since it is the only
	// loopback address guaranteed on all platforms (macOS does not enable
	// 127.0.0.2+ by default). The default-case assertion below confirms
	// that omitting the option also produces 127.0.0.1.
	ln, err := client.Listen(
		context.Background(), "default", "my-sandbox", 8080, 0,
		WithBindAddress("127.0.0.1"),
	)
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	require.True(t, ok, "expected *net.TCPAddr")
	assert.Equal(t, "127.0.0.1", tcpAddr.IP.String(),
		"listener should bind to the address specified by WithBindAddress")

	// Also verify that without WithBindAddress the default is 127.0.0.1.
	lnDefault, err := client.Listen(
		context.Background(), "default", "my-sandbox", 8080, 0,
	)
	require.NoError(t, err)
	defer func() { _ = lnDefault.Close() }()

	defaultAddr, ok := lnDefault.Addr().(*net.TCPAddr)
	require.True(t, ok, "expected *net.TCPAddr")
	assert.Equal(t, "127.0.0.1", defaultAddr.IP.String(),
		"default bind address should be 127.0.0.1")
}

// --- SSH tunnel transport tests ---

// mockSSHClient implements SSHInterface for testing the SSH tunnel path.
type mockSSHClient struct {
	mu          sync.Mutex
	tunnelCalls int
}

func (m *mockSSHClient) CreateSession(_ context.Context, _, _ string) (*SSHSession, error) {
	return nil, fmt.Errorf("not implemented in mock")
}

func (m *mockSSHClient) RevokeSession(_ context.Context, _, _ string, _ ...DeleteOptions) (*DeletionResult, error) {
	return nil, fmt.Errorf("not implemented in mock")
}

// Tunnel returns a pipe that echoes data back, and increments the call counter.
func (m *mockSSHClient) Tunnel(_ context.Context, _, _ string, _ uint32, _ ...TunnelOption) (io.ReadWriteCloser, error) {
	m.mu.Lock()
	m.tunnelCalls++
	m.mu.Unlock()

	// Create a pipe-based echo tunnel: read from one end, write back to the other.
	clientReader, serverWriter := io.Pipe()
	serverReader, clientWriter := io.Pipe()

	// Echo goroutine: copy everything from server reader to server writer.
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := serverReader.Read(buf)
			if err != nil {
				_ = serverWriter.Close()
				return
			}
			if _, wErr := serverWriter.Write(buf[:n]); wErr != nil {
				return
			}
		}
	}()

	return &pipeRWC{Reader: clientReader, Writer: clientWriter, closers: []io.Closer{clientReader, clientWriter, serverReader, serverWriter}}, nil
}

// pipeRWC wraps a Reader and Writer into an io.ReadWriteCloser.
type pipeRWC struct {
	io.Reader
	io.Writer
	closers []io.Closer
}

func (p *pipeRWC) Close() error {
	for _, c := range p.closers {
		_ = c.Close()
	}
	return nil
}

func TestTCPListen_WithSSHTunnel(t *testing.T) {
	mock := newMockTCPServer()

	// Set up the gRPC connection (needed for tcpClient even though SSH path
	// won't use Forward).
	lis := bufconn.Listen(bufSize)
	srv := grpc.NewServer()
	pb.RegisterOpenShellServer(srv, mock)
	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(_ context.Context, _ string) (net.Conn, error) {
			return lis.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	defer func() {
		_ = conn.Close()
		srv.Stop()
	}()

	sshMock := &mockSSHClient{}
	client := newTCPClient(conn, &stubSandboxResolver{}, sshMock)

	ln, err := client.Listen(
		context.Background(), "default", "my-sandbox", 8080, 0,
		WithSSHTunnel(),
		WithListenServiceID("ssh-svc"),
	)
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	// Connect and send data through the SSH tunnel path.
	c, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)

	payload := []byte("ssh-tunnel-test")
	_, err = c.Write(payload)
	require.NoError(t, err)

	buf := make([]byte, 256)
	n, err := c.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, string(payload), string(buf[:n]),
		"data should echo through SSH tunnel")

	// Verify that Tunnel was called (not Forward).
	sshMock.mu.Lock()
	calls := sshMock.tunnelCalls
	sshMock.mu.Unlock()
	assert.Equal(t, 1, calls, "SSH Tunnel should have been called exactly once")

	// Verify no Forward calls happened on the mock TCP server.
	mock.mu.Lock()
	initFrame := mock.lastInit
	mock.mu.Unlock()
	assert.Nil(t, initFrame, "TCP Forward should not have been called when using SSH tunnel")

	_ = c.Close()
}

func TestTCPListen_CallerSpecifiedPort(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	const wantPort = 19876
	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, wantPort)
	require.NoError(t, err)
	require.NotNil(t, ln)
	defer func() { _ = ln.Close() }()

	tcpAddr, ok := ln.Addr().(*net.TCPAddr)
	require.True(t, ok)
	assert.Equal(t, wantPort, tcpAddr.Port, "listener should bind to the exact port requested")

	c, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer func() { _ = c.Close() }()

	_, err = c.Write([]byte("fixed-port"))
	require.NoError(t, err)

	buf := make([]byte, 64)
	n, err := c.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, "fixed-port", string(buf[:n]))
}

func TestTCPListen_ServiceIDPropagated(t *testing.T) {
	mock := newMockTCPServer()
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0,
		WithListenServiceID("test-svc-id"),
	)
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	c, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)

	_, err = c.Write([]byte("svc-id-test"))
	require.NoError(t, err)
	buf := make([]byte, 64)
	_, err = c.Read(buf)
	require.NoError(t, err)
	_ = c.Close()

	mock.mu.Lock()
	init := mock.lastInit
	mock.mu.Unlock()

	require.NotNil(t, init, "mock should have received the init frame")
	assert.Equal(t, "test-svc-id", init.GetServiceId(),
		"Listen should propagate service ID to the Forward init frame")
}

func TestTCPListen_WithSSHTunnel_NilSSH(t *testing.T) {
	mock := newMockTCPServer()
	lis := bufconn.Listen(bufSize)
	srv := grpc.NewServer()
	pb.RegisterOpenShellServer(srv, mock)
	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(_ context.Context, _ string) (net.Conn, error) {
			return lis.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	defer func() {
		_ = conn.Close()
		srv.Stop()
	}()

	client := newTCPClient(conn, &stubSandboxResolver{}, nil)
	_, err = client.Listen(context.Background(), "default", "my-sandbox", 8080, 0, WithSSHTunnel())
	require.Error(t, err)
	assert.True(t, IsInvalidArgument(err), "WithSSHTunnel with nil SSH client should return InvalidArgument")
}

// --- Failure injection helpers ---

// flippableResolver extends stubSandboxResolver with a mutex-guarded error
// that can be toggled at runtime (set to nil to stop failing).
type flippableResolver struct {
	mu      sync.Mutex
	failErr error
}

func (r *flippableResolver) Get(_ context.Context, _, name string) (*Sandbox, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.failErr != nil {
		return nil, r.failErr
	}
	return &Sandbox{ID: "sb-" + name, Name: name}, nil
}

func (r *flippableResolver) Create(context.Context, string, string, *SandboxSpec, ...CreateOption) (*Sandbox, error) {
	panic("not implemented")
}
func (r *flippableResolver) List(string, ...ListOptions) (*Pager[*Sandbox], error) {
	panic("not implemented")
}
func (r *flippableResolver) ListAll(context.Context, string, ...ListOptions) ([]*Sandbox, error) {
	panic("not implemented")
}
func (r *flippableResolver) Delete(context.Context, string, string, ...DeleteOptions) (*DeletionResult, error) {
	panic("not implemented")
}
func (r *flippableResolver) AttachProvider(context.Context, string, string, string, uint64) (*AttachProviderResult, error) {
	panic("not implemented")
}
func (r *flippableResolver) DetachProvider(context.Context, string, string, string, uint64) (*DetachProviderResult, error) {
	panic("not implemented")
}
func (r *flippableResolver) GetProviderStatus(context.Context, string, string, string, string) (*ProviderReadinessStatus, error) {
	panic("not implemented")
}
func (r *flippableResolver) ListProviders(string, string, ...ListOptions) (*Pager[*Provider], error) {
	panic("not implemented")
}
func (r *flippableResolver) ListAllProviders(context.Context, string, string, ...ListOptions) ([]*Provider, error) {
	panic("not implemented")
}
func (r *flippableResolver) WaitReady(context.Context, string, string, ...WaitOptions) (*Sandbox, error) {
	panic("not implemented")
}
func (r *flippableResolver) Watch(context.Context, string, string, ...WatchOptions) (WatchInterface[*Sandbox], error) {
	panic("not implemented")
}
func (r *flippableResolver) GetLogs(context.Context, string, string, ...LogOption) (*LogResult, error) {
	panic("not implemented")
}
func (r *flippableResolver) Stop(context.Context, string, string) (*Sandbox, error) {
	panic("not implemented")
}
func (r *flippableResolver) Start(context.Context, string, string) (*Sandbox, error) {
	panic("not implemented")
}
func (r *flippableResolver) WaitStopped(context.Context, string, string, ...WaitOptions) (*Sandbox, error) {
	panic("not implemented")
}

// --- Failure injection tests ---

func TestTCPListen_TunnelSetupRetry(t *testing.T) {
	mock := newMockTCPServer()

	lis := bufconn.Listen(bufSize)
	srv := grpc.NewServer()
	pb.RegisterOpenShellServer(srv, mock)
	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(_ context.Context, _ string) (net.Conn, error) {
			return lis.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	defer func() {
		_ = conn.Close()
		srv.Stop()
	}()

	// Use a resolver that fails initially, then succeeds.
	resolver := &flippableResolver{
		failErr: &StatusError{Code: ErrorUnavailable, Message: "sandbox unreachable"},
	}
	client := newTCPClient(conn, resolver, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	inner, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)

	tl := &tunnelListener{
		inner:       inner,
		ctx:         ctx,
		cancel:      cancel,
		tcp:         client,
		sandboxName: "my-sandbox",
		remotePort:  8080,
		cfg:         listenConfig{bindAddress: "127.0.0.1"},
	}

	tl.wg.Add(1)
	go tl.acceptLoop()

	// First connection triggers Forward which fails (resolver returns error).
	c1, err := net.Dial("tcp", inner.Addr().String())
	require.NoError(t, err)
	defer func() { _ = c1.Close() }()

	time.Sleep(50 * time.Millisecond)

	// Clear the error so the next Forward succeeds.
	resolver.mu.Lock()
	resolver.failErr = nil
	resolver.mu.Unlock()

	// Second connection should succeed through the retry loop.
	c2, err := net.Dial("tcp", inner.Addr().String())
	require.NoError(t, err)
	defer func() { _ = c2.Close() }()

	_, err = c2.Write([]byte("retry-ok"))
	require.NoError(t, err)
	buf := make([]byte, 32)
	n, err := c2.Read(buf)
	require.NoError(t, err)
	assert.Equal(t, "retry-ok", string(buf[:n]))

	_ = tl.Close()
}

func TestTCPListen_TunnelFailureWithContextCancel(t *testing.T) {
	mock := newMockTCPServer()

	lis := bufconn.Listen(bufSize)
	srv := grpc.NewServer()
	pb.RegisterOpenShellServer(srv, mock)
	go func() { _ = srv.Serve(lis) }()

	conn, err := grpc.NewClient("passthrough:///bufconn",
		grpc.WithContextDialer(func(_ context.Context, _ string) (net.Conn, error) {
			return lis.Dial()
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	defer func() {
		_ = conn.Close()
		srv.Stop()
	}()

	// Resolver always fails: Forward will error on every attempt.
	resolver := &flippableResolver{
		failErr: &StatusError{Code: ErrorUnavailable, Message: "permanent failure"},
	}
	client := newTCPClient(conn, resolver, nil)

	ctx, cancel := context.WithCancel(context.Background())

	ln, err := client.Listen(ctx, "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)

	// Trigger a connection that will fail tunnel setup.
	c, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	_ = c.Close()

	// Give the internal accept loop time to enter tunnel setup.
	time.Sleep(50 * time.Millisecond)

	// Cancel context: the context-watcher goroutine in Listen() calls
	// Close(), which closes the inner listener and stops the accept loop.
	cancel()
	require.Eventually(t, func() bool {
		return ln.Close() == nil
	}, 5*time.Second, 10*time.Millisecond)
}

// gatedResolver lets a test control how long tunnel setup (Get) takes.
type gatedResolver struct {
	stubSandboxResolver
	gate func(ctx context.Context) error
}

func (r *gatedResolver) Get(ctx context.Context, workspace, name string) (*Sandbox, error) {
	if err := r.gate(ctx); err != nil {
		return nil, err
	}
	return r.stubSandboxResolver.Get(ctx, workspace, name)
}

func echoOnce(addr, msg string) error {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := conn.Write([]byte(msg)); err != nil {
		return err
	}
	buf := make([]byte, len(msg))
	if _, err := io.ReadFull(conn, buf); err != nil {
		return err
	}
	if string(buf) != msg {
		return fmt.Errorf("expected %q, got %q", msg, buf)
	}
	return nil
}

func TestTCPListen_ConcurrentTunnelSetup(t *testing.T) {
	const numConns = 4
	var arrived atomic.Int32
	allArrived := make(chan struct{})
	gateErrs := make(chan error, numConns)

	// Each setup waits for all the others, which only completes when the
	// accept loop does not serialize tunnel setup.
	resolver := &gatedResolver{gate: func(ctx context.Context) error {
		if arrived.Add(1) == numConns {
			close(allArrived)
		}
		select {
		case <-allArrived:
			return nil
		case <-ctx.Done():
			gateErrs <- ctx.Err()
			return ctx.Err()
		case <-time.After(2 * time.Second):
			err := errors.New("tunnel setup was serialized")
			gateErrs <- err
			return err
		}
	}}
	client, cleanup := setupTCPTestWithResolver(t, newMockTCPServer(), resolver)
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	errCh := make(chan error, numConns)
	for i := range numConns {
		go func() { errCh <- echoOnce(ln.Addr().String(), fmt.Sprintf("msg-%d", i)) }()
	}
	var echoErrs []error
	for range numConns {
		echoErrs = append(echoErrs, <-errCh)
	}
	select {
	case err := <-gateErrs:
		t.Fatalf("gate failed: %v", err)
	default:
	}
	for _, err := range echoErrs {
		require.NoError(t, err)
	}
}

// requireEOF requires that the next read on conn reports io.EOF.
func requireEOF(t *testing.T, conn net.Conn, timeout time.Duration) {
	t.Helper()
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(timeout)))
	_, err := conn.Read(make([]byte, 1))
	require.ErrorIs(t, err, io.EOF)
}

func TestTCPListen_HungSetupDoesNotBlockOthers(t *testing.T) {
	var calls atomic.Int32
	resolver := &gatedResolver{gate: func(ctx context.Context) error {
		if calls.Add(1) == 1 {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}}
	client, cleanup := setupTCPTestWithResolver(t, newMockTCPServer(), resolver)
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)

	hung, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer func() { _ = hung.Close() }()
	require.Eventually(t, func() bool { return calls.Load() == 1 }, 5*time.Second, 5*time.Millisecond)

	require.NoError(t, echoOnce(ln.Addr().String(), "second"))

	// Close cancels the hung setup instead of waiting on it.
	closed := make(chan error, 1)
	go func() { closed <- ln.Close() }()
	select {
	case err := <-closed:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("Close did not return while a tunnel setup was hung")
	}
	requireEOF(t, hung, time.Second)
}

// delayedReplyServer reads the request and, after a clean upload EOF, either
// sends a delayed response or waits for cancellation.
type delayedReplyServer struct {
	pb.UnimplementedOpenShellServer
	delay            time.Duration
	response         []byte
	responseCount    int
	responseInterval time.Duration
	waitForCancel    bool
	gotData          chan struct{}
	uploadEOF        chan struct{}
	once             sync.Once
	eofOnce          sync.Once
	done             chan error
}

func newDelayedReplyServer(delay time.Duration, response []byte) *delayedReplyServer {
	return &delayedReplyServer{
		delay:         delay,
		response:      response,
		responseCount: 1,
		gotData:       make(chan struct{}),
		uploadEOF:     make(chan struct{}),
		done:          make(chan error, 1),
	}
}

func (s *delayedReplyServer) ForwardTcp(stream grpc.BidiStreamingServer[pb.TcpForwardFrame, pb.TcpForwardFrame]) error { //nolint:revive // proto-generated method name
	err := s.forward(stream)
	s.done <- err
	return err
}

func (s *delayedReplyServer) forward(stream grpc.BidiStreamingServer[pb.TcpForwardFrame, pb.TcpForwardFrame]) error {
	frame, err := stream.Recv()
	if err != nil {
		return err
	}
	if frame.GetInit() == nil {
		return status.Errorf(codes.InvalidArgument, "first frame must be init")
	}
	for {
		frame, err = stream.Recv()
		if err == io.EOF {
			s.eofOnce.Do(func() { close(s.uploadEOF) })
			if s.waitForCancel {
				<-stream.Context().Done()
				return status.FromContextError(stream.Context().Err()).Err()
			}
			if s.delay > 0 {
				time.Sleep(s.delay)
			}
			if len(s.response) == 0 {
				return nil
			}
			for i := range s.responseCount {
				if i > 0 && s.responseInterval > 0 {
					select {
					case <-time.After(s.responseInterval):
					case <-stream.Context().Done():
						return status.FromContextError(stream.Context().Err()).Err()
					}
				}
				if err := stream.Send(&pb.TcpForwardFrame{
					Payload: &pb.TcpForwardFrame_Data{Data: s.response},
				}); err != nil {
					return err
				}
			}
			return nil
		}
		if err != nil {
			return err
		}
		if len(frame.GetData()) > 0 {
			s.once.Do(func() { close(s.gotData) })
		}
	}
}

func TestTCPListen_HalfCloseDeliversResponse(t *testing.T) {
	mock := newDelayedReplyServer(200*time.Millisecond, []byte("RESPONSE"))
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0, WithHalfCloseIdleTimeout(time.Second))
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	_, err = conn.Write([]byte("REQUEST"))
	require.NoError(t, err)
	require.NoError(t, conn.(*net.TCPConn).CloseWrite())

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	body, err := io.ReadAll(conn)
	require.NoError(t, err)
	assert.Equal(t, "RESPONSE", string(body))
}

func TestTCPListen_FullCloseTearsDown(t *testing.T) {
	mock := newDelayedReplyServer(0, nil)
	// CloseSend and cancellation can arrive in either order. A reset must
	// cancel the RPC, so upload EOF alone must not let the mock finish.
	mock.waitForCancel = true
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	_, err = conn.Write([]byte("REQUEST"))
	require.NoError(t, err)

	select {
	case <-mock.gotData:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not receive the request")
	}

	// A hard close resets the socket. The bridge must cancel the stream
	// rather than treat the reset as a half-close it can answer later.
	tcpConn := conn.(*net.TCPConn)
	require.NoError(t, tcpConn.SetLinger(0))
	require.NoError(t, tcpConn.Close())

	select {
	case err := <-mock.done:
		require.Error(t, err)
		assert.NotErrorIs(t, err, io.EOF)
		st, ok := status.FromError(err)
		require.True(t, ok)
		assert.Equal(t, codes.Canceled, st.Code())
	case <-time.After(2 * time.Second):
		t.Fatal("full close left the forward stream open")
	}
}

func TestTCPForward_CancellationAroundUploadEOF(t *testing.T) {
	for _, uploadEOFFirst := range []bool{false, true} {
		name := "cancellation_first"
		if uploadEOFFirst {
			name = "upload_eof_first"
		}
		t.Run(name, func(t *testing.T) {
			mock := newDelayedReplyServer(0, nil)
			mock.waitForCancel = true
			client, cleanup := setupTCPTest(t, mock)
			defer cleanup()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			conn, err := client.Forward(ctx, "default", "my-sandbox", 8080)
			require.NoError(t, err)
			defer func() { _ = conn.Close() }()
			_, err = conn.Write([]byte("REQUEST"))
			require.NoError(t, err)
			select {
			case <-mock.gotData:
			case <-time.After(2 * time.Second):
				t.Fatal("server did not receive the request")
			}
			if uploadEOFFirst {
				require.NoError(t, conn.(*tcpForwardConn).CloseWrite())
				select {
				case <-mock.uploadEOF:
				case <-time.After(2 * time.Second):
					t.Fatal("server did not receive upload EOF")
				}
				require.NoError(t, conn.Close())
			} else {
				// Do not send EOF until the server has observed cancellation.
				cancel()
			}
			select {
			case err := <-mock.done:
				assert.Equal(t, codes.Canceled, status.Code(err))
			case <-time.After(2 * time.Second):
				t.Fatal("server did not observe cancellation")
			}
		})
	}
}

func TestTCPListen_ClientEOFCancellation(t *testing.T) {
	for _, halfClose := range []bool{false, true} {
		name := "ordinary_close"
		if halfClose {
			name = "half_close"
		}
		t.Run(name, func(t *testing.T) {
			mock := newDelayedReplyServer(0, nil)
			mock.waitForCancel = true
			client, cleanup := setupTCPTest(t, mock)
			defer cleanup()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ln, err := client.Listen(ctx, "default", "my-sandbox", 8080, 0)
			require.NoError(t, err)
			defer func() { _ = ln.Close() }()
			conn, err := net.Dial("tcp", ln.Addr().String())
			require.NoError(t, err)
			defer func() { _ = conn.Close() }()
			_, err = conn.Write([]byte("REQUEST"))
			require.NoError(t, err)
			if halfClose {
				require.NoError(t, conn.(*net.TCPConn).CloseWrite())
			} else {
				require.NoError(t, conn.Close())
			}
			select {
			case <-mock.uploadEOF:
			case <-time.After(2 * time.Second):
				t.Fatal("server did not receive upload EOF")
			}
			// A silent reply stream must still respond to listener cancellation.
			cancel()
			select {
			case err := <-mock.done:
				assert.Equal(t, codes.Canceled, status.Code(err))
			case <-time.After(2 * time.Second):
				t.Fatal("listener cancellation left the stream open")
			}
		})
	}
}

// completedReplyServer finishes the RPC after replying, without waiting for
// the client to close its upload side.
type completedReplyServer struct {
	pb.UnimplementedOpenShellServer
	response []byte
}

func (s *completedReplyServer) ForwardTcp(stream grpc.BidiStreamingServer[pb.TcpForwardFrame, pb.TcpForwardFrame]) error { //nolint:revive // proto-generated method name
	frame, err := stream.Recv()
	if err != nil {
		return err
	}
	if frame.GetInit() == nil {
		return status.Errorf(codes.InvalidArgument, "first frame must be init")
	}
	if _, err := stream.Recv(); err != nil {
		return err
	}
	for remaining := s.response; len(remaining) > 0; {
		n := min(len(remaining), 64*1024)
		if err := stream.Send(&pb.TcpForwardFrame{
			Payload: &pb.TcpForwardFrame_Data{Data: remaining[:n]},
		}); err != nil {
			return err
		}
		remaining = remaining[n:]
	}
	return nil
}

func TestTCPListen_ServerCompletionTearsDown(t *testing.T) {
	response := bytes.Repeat([]byte("RESPONSE"), 16384)
	client, cleanup := setupTCPTest(t, &completedReplyServer{response: response})
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	_, err = conn.Write([]byte("REQUEST"))
	require.NoError(t, err)
	// Keep the client's upload side open after reading the entire response.
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	body, err := io.ReadAll(conn)
	require.NoError(t, err)
	require.Equal(t, response, body)

	// Stop accepting without canceling the listener context, so cancellation
	// cannot hide a bridge that still waits for the client's upload EOF.
	tl := ln.(*tunnelListener)
	require.NoError(t, tl.inner.Close())
	bridgesDone := make(chan struct{})
	go func() {
		tl.wg.Wait()
		close(bridgesDone)
	}()
	select {
	case <-bridgesDone:
	case <-time.After(2 * time.Second):
		t.Fatal("server completion left the bridge open")
	}
}

// A service can answer and close before it has read the whole request, like an
// HTTP server that rejects a large upload with a 413.
func TestTCPListen_EarlyReplyDuringUpload(t *testing.T) {
	response := bytes.Repeat([]byte("RESPONSE"), 256*1024)
	client, cleanup := setupTCPTest(t, &completedReplyServer{response: response})
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	uploadErr := make(chan error, 1)
	go func() {
		_, err := conn.Write(make([]byte, 16*1024*1024))
		uploadErr <- err
	}()
	// Let the RPC end while most of the reply is still unread.
	time.Sleep(100 * time.Millisecond)

	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	body, err := io.ReadAll(conn)
	require.NoError(t, err)
	require.Equal(t, len(response), len(body))
	assert.True(t, bytes.Equal(response, body))
	require.NoError(t, <-uploadErr)
}

func TestTCPListen_HalfCloseIdleTimeoutOptions(t *testing.T) {
	client, cleanup := setupTCPTest(t, newMockTCPServer())
	defer cleanup()
	for _, tt := range []struct {
		name string
		opts []ListenOption
		want time.Duration
	}{
		{name: "default", want: 30 * time.Second},
		{name: "custom", opts: []ListenOption{WithHalfCloseIdleTimeout(time.Minute)}, want: time.Minute},
		{name: "disabled", opts: []ListenOption{WithHalfCloseIdleTimeout(0)}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0, tt.opts...)
			require.NoError(t, err)
			defer func() { _ = ln.Close() }()
			assert.Equal(t, tt.want, ln.(*tunnelListener).cfg.halfCloseIdleTimeout)
		})
	}
	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0, WithHalfCloseIdleTimeout(-time.Second))
	require.Error(t, err)
	assert.True(t, IsInvalidArgument(err))
	assert.Nil(t, ln)
}

type idleSSHServer struct {
	*mockSSHServer
	forward *delayedReplyServer
}

func (s *idleSSHServer) ForwardTcp(stream grpc.BidiStreamingServer[pb.TcpForwardFrame, pb.TcpForwardFrame]) error { //nolint:revive // proto-generated method name
	return s.forward.ForwardTcp(stream)
}

func TestTCPListen_OrdinaryCloseIdleTimeout(t *testing.T) {
	for _, useSSH := range []bool{false, true} {
		name := "tcp"
		if useSSH {
			name = "ssh"
		}
		t.Run(name, func(t *testing.T) {
			forward := newDelayedReplyServer(0, nil)
			forward.waitForCancel = true
			var server pb.OpenShellServer = forward
			ssh := newMockSSHServer()
			if useSSH {
				server = &idleSSHServer{mockSSHServer: ssh, forward: forward}
			}
			client, cleanup := setupTCPTest(t, server)
			defer cleanup()
			client.ssh = &sshClient{client: client.client, sandboxes: &stubSandboxResolver{}}
			opts := []ListenOption{WithHalfCloseIdleTimeout(50 * time.Millisecond)}
			if useSSH {
				opts = append(opts, WithSSHTunnel())
			}
			ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0, opts...)
			require.NoError(t, err)
			defer func() { _ = ln.Close() }()
			// A second connection proves expiration cancels only its tunnel and
			// leaves the shared forwarding listener available.
			for i := range 2 {
				conn, err := net.Dial("tcp", ln.Addr().String())
				require.NoError(t, err)
				_, err = conn.Write([]byte("REQUEST"))
				require.NoError(t, err)
				require.NoError(t, conn.Close()) // Ordinary FIN, without SetLinger(0).
				select {
				case err := <-forward.done:
					assert.Equal(t, codes.Canceled, status.Code(err))
				case <-time.After(2 * time.Second):
					t.Fatal("idle drain did not cancel the individual tunnel")
				}
				require.NoError(t, ln.(*tunnelListener).ctx.Err())
				if useSSH {
					require.Eventually(t, func() bool {
						ssh.mu.Lock()
						defer ssh.mu.Unlock()
						return ssh.revokeCount == i+1 && !ssh.tokens["tok-my-sandbox"]
					}, 2*time.Second, 10*time.Millisecond, "idle tunnel must revoke its SSH session")
				}
			}
		})
	}
}

func TestTCPListen_HalfCloseIdleTimeoutResetsOnReply(t *testing.T) {
	mock := newDelayedReplyServer(0, []byte("RESPONSE"))
	mock.responseCount = 20
	mock.responseInterval = 50 * time.Millisecond
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()
	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0, WithHalfCloseIdleTimeout(500*time.Millisecond))
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	_, err = conn.Write([]byte("REQUEST"))
	require.NoError(t, err)
	require.NoError(t, conn.(*net.TCPConn).CloseWrite())
	require.NoError(t, conn.SetReadDeadline(time.Now().Add(5*time.Second)))
	body, err := io.ReadAll(conn)
	require.NoError(t, err)
	// The response lasts longer than the idle limit, but every chunk arrives
	// within it. An absolute drain deadline would truncate this response.
	assert.Equal(t, bytes.Repeat(mock.response, mock.responseCount), body)
}

func TestTCPListen_HalfCloseIdleTimeoutDisabled(t *testing.T) {
	mock := newDelayedReplyServer(0, nil)
	mock.waitForCancel = true
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()
	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0, WithHalfCloseIdleTimeout(0))
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	_, err = conn.Write([]byte("REQUEST"))
	require.NoError(t, err)
	require.NoError(t, conn.(*net.TCPConn).CloseWrite())
	select {
	case <-mock.uploadEOF:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not receive upload EOF")
	}
	select {
	case err := <-mock.done:
		t.Fatalf("disabled drain limit canceled the stream: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	require.NoError(t, ln.Close())
	select {
	case err := <-mock.done:
		assert.Equal(t, codes.Canceled, status.Code(err))
	case <-time.After(2 * time.Second):
		t.Fatal("listener close did not cancel the unlimited drain")
	}
}

func TestTCPListen_HalfCloseIdleTimeoutStartsAtEOF(t *testing.T) {
	mock := newDelayedReplyServer(0, nil)
	mock.waitForCancel = true
	client, cleanup := setupTCPTest(t, mock)
	defer cleanup()
	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0, WithHalfCloseIdleTimeout(50*time.Millisecond))
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()
	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
	_, err = conn.Write([]byte("REQUEST"))
	require.NoError(t, err)
	select {
	case <-mock.gotData:
	case <-time.After(2 * time.Second):
		t.Fatal("server did not receive the request")
	}
	select {
	case err := <-mock.done:
		t.Fatalf("drain limit applied before local EOF: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	require.NoError(t, conn.(*net.TCPConn).CloseWrite())
	select {
	case err := <-mock.done:
		assert.Equal(t, codes.Canceled, status.Code(err))
	case <-time.After(2 * time.Second):
		t.Fatal("local EOF did not start the idle drain limit")
	}
}

type observedWriteConn struct {
	net.Conn
	partialTimeouts atomic.Int32
	zeroTimeouts    atomic.Int32
}

func (c *observedWriteConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		if n > 0 {
			c.partialTimeouts.Add(1)
		} else {
			c.zeroTimeouts.Add(1)
		}
	}
	return n, err
}

func setupReplyDrainBridge(t *testing.T, response []byte, idle time.Duration) (*net.TCPConn, *observedWriteConn, <-chan struct{}) {
	t.Helper()
	tcp, cleanup := setupTCPTest(t, &completedReplyServer{response: response})
	t.Cleanup(cleanup)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	tunnel, err := tcp.Forward(ctx, "default", "my-sandbox", 8080)
	require.NoError(t, err)
	t.Cleanup(func() { _ = tunnel.Close() })
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = ln.Close() })
	conn, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	client := conn.(*net.TCPConn)
	t.Cleanup(func() { _ = client.Close() })
	require.NoError(t, client.SetReadBuffer(4096))
	accepted, err := ln.Accept()
	require.NoError(t, err)
	local := accepted.(*net.TCPConn)
	require.NoError(t, local.SetWriteBuffer(4096))
	observed := &observedWriteConn{Conn: local}
	done := make(chan struct{})
	go func() {
		(&tunnelListener{ctx: ctx, cfg: listenConfig{halfCloseIdleTimeout: idle}}).bridge(observed, tunnel)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("bridge failed to stop during cleanup")
		}
	})
	_, err = client.Write([]byte("REQUEST"))
	require.NoError(t, err)
	return client, observed, done
}

// uploadEOFConn models a completed local upload while its net.Pipe write side
// remains available for replies. Pipe deadlines expose partial writes without
// relying on OS-specific TCP receive-window update thresholds.
type uploadEOFConn struct {
	net.Conn
	request io.Reader
}

func (c *uploadEOFConn) Read(p []byte) (int, error) { return c.request.Read(p) }

func TestTCPListen_HalfCloseIdleTimeoutPreservesPartialWrites(t *testing.T) {
	response := bytes.Repeat([]byte("RESPONSE"), 1024)
	tcp, cleanup := setupTCPTest(t, &completedReplyServer{response: response})
	defer cleanup()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	tunnel, err := tcp.Forward(ctx, "default", "my-sandbox", 8080)
	require.NoError(t, err)
	defer func() { _ = tunnel.Close() }()
	local, client := net.Pipe()
	defer func() { _ = client.Close() }()
	observed := &observedWriteConn{Conn: &uploadEOFConn{Conn: local, request: bytes.NewReader([]byte("REQUEST"))}}
	done := make(chan struct{})
	go func() {
		(&tunnelListener{ctx: ctx, cfg: listenConfig{halfCloseIdleTimeout: 250 * time.Millisecond}}).bridge(observed, tunnel)
		close(done)
	}()
	require.NoError(t, client.SetReadDeadline(time.Now().Add(5*time.Second)))
	var body []byte
	buf := make([]byte, 256)
	pace := time.NewTicker(20 * time.Millisecond)
	defer pace.Stop()
	for {
		<-pace.C
		n, err := client.Read(buf)
		body = append(body, buf[:n]...)
		if err != nil {
			require.ErrorIs(t, err, io.EOF)
			break
		}
	}
	require.Equal(t, len(response), len(body), "a progressing socket write must not be treated as idle (partial timeouts: %d, zero-progress timeouts: %d)", observed.partialTimeouts.Load(), observed.zeroTimeouts.Load())
	assert.Equal(t, response, body, "retries must send only the unwritten suffix")
	assert.Positive(t, observed.partialTimeouts.Load(), "must exercise a partial write with a timeout")
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("completed reply left the bridge running")
	}
}

func TestTCPListen_HalfCloseIdleTimeoutStopsBlockedWrite(t *testing.T) {
	response := bytes.Repeat([]byte("RESPONSE"), 1024*1024)
	idle := 200 * time.Millisecond
	client, _, done := setupReplyDrainBridge(t, response, idle)
	// Wait for the response to start, then stop reading with upload still open.
	require.NoError(t, client.SetReadDeadline(time.Now().Add(2*time.Second)))
	_, err := io.ReadFull(client, make([]byte, 1024))
	require.NoError(t, err)
	select {
	case <-done:
		t.Fatal("idle drain began before local EOF")
	case <-time.After(2 * idle):
	}
	// EOF must install a deadline even on the write already blocked above.
	require.NoError(t, client.CloseWrite())
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("a reader with no write progress kept the tunnel alive")
	}
}

func TestTCPListen_FailedSetupClosesConn(t *testing.T) {
	resolver := &flippableResolver{
		failErr: &StatusError{Code: ErrorUnavailable, Message: "sandbox unreachable"},
	}
	client, cleanup := setupTCPTestWithResolver(t, newMockTCPServer(), resolver)
	defer cleanup()

	ln, err := client.Listen(context.Background(), "default", "my-sandbox", 8080, 0)
	require.NoError(t, err)
	defer func() { _ = ln.Close() }()

	c, err := net.Dial("tcp", ln.Addr().String())
	require.NoError(t, err)
	defer func() { _ = c.Close() }()
	requireEOF(t, c, 2*time.Second)
}

// scriptedListener returns the next entry of errs from each Accept. A nil
// entry, or none left, accepts as usual.
type scriptedListener struct {
	net.Listener
	errs []error
}

func (l *scriptedListener) Accept() (net.Conn, error) {
	if len(l.errs) > 0 {
		err := l.errs[0]
		l.errs = l.errs[1:]
		if err != nil {
			return nil, &net.OpError{Op: "accept", Net: "tcp", Err: err}
		}
	}
	return l.Listener.Accept()
}

func startScriptedListen(t *testing.T, client *tcpClient, errs ...error) *tunnelListener {
	t.Helper()
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	tl := &tunnelListener{
		inner:       &scriptedListener{Listener: inner, errs: errs},
		ctx:         ctx,
		cancel:      cancel,
		tcp:         client,
		sandboxName: "my-sandbox",
		remotePort:  8080,
	}
	tl.wg.Add(1)
	go tl.acceptLoop()
	t.Cleanup(func() { _ = tl.Close() })
	return tl
}

func TestTCPListen_TemporaryAcceptError(t *testing.T) {
	client, cleanup := setupTCPTest(t, newMockTCPServer())
	defer cleanup()

	tl := startScriptedListen(t, client, syscall.EMFILE, syscall.ENFILE)
	require.NoError(t, echoOnce(tl.Addr().String(), "hello"))
}

func TestTCPListen_PermanentAcceptError(t *testing.T) {
	client, cleanup := setupTCPTest(t, newMockTCPServer())
	defer cleanup()

	tl := startScriptedListen(t, client, nil, errors.New("accept failed"))
	addr := tl.Addr().String()
	conn, err := net.Dial("tcp", addr)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	require.Eventually(t, func() bool {
		c, err := net.Dial("tcp", addr)
		if err == nil {
			_ = c.Close()
		}
		return err != nil
	}, 2*time.Second, 10*time.Millisecond, "the port stayed open with nothing accepting")

	// The connection accepted before the error keeps working.
	require.NoError(t, conn.SetDeadline(time.Now().Add(5*time.Second)))
	_, err = conn.Write([]byte("hello"))
	require.NoError(t, err)
	buf := make([]byte, 5)
	_, err = io.ReadFull(conn, buf)
	require.NoError(t, err)
	assert.Equal(t, "hello", string(buf))

	require.NoError(t, tl.Close())
}

// exhaustedListener fails every Accept as if the process had no free file
// descriptors, and records when it was called.
type exhaustedListener struct {
	net.Listener
	calls []time.Time
}

func (l *exhaustedListener) Accept() (net.Conn, error) {
	l.calls = append(l.calls, time.Now())
	return nil, &net.OpError{Op: "accept", Net: "tcp", Err: syscall.EMFILE}
}

func (l *exhaustedListener) Close() error { return nil }

func TestTCPListen_AcceptBackoff(t *testing.T) {
	for name, stop := range map[string]func(*tunnelListener){
		"close":  func(tl *tunnelListener) { _ = tl.Close() },
		"cancel": func(tl *tunnelListener) { tl.cancel() },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				inner := &exhaustedListener{}
				tl := &tunnelListener{inner: inner, ctx: ctx, cancel: cancel}
				tl.wg.Add(1)
				go tl.acceptLoop()

				// The tenth call comes after 2.275 s, and the next a second later.
				time.Sleep(2500 * time.Millisecond)
				stopped := time.Now()
				stop(tl)
				tl.wg.Wait()
				assert.Zero(t, time.Since(stopped), "stopping waited for the backoff")

				var delays []int64
				for i := 1; i < len(inner.calls); i++ {
					delays = append(delays, inner.calls[i].Sub(inner.calls[i-1]).Milliseconds())
				}
				assert.Equal(t, []int64{5, 10, 20, 40, 80, 160, 320, 640, 1000}, delays)
			})
		})
	}
}
