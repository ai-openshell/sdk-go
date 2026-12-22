// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package edge

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"

	v1 "github.com/ai-openshell/sdk-go/openshell/v1"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	"github.com/coder/websocket"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

// echoWSHandler accepts a WebSocket connection and echoes every binary
// message back to the sender until the client disconnects.
func echoWSHandler(w http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		InsecureSkipVerify: true,
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer func() { _ = conn.CloseNow() }()

	ctx := r.Context()
	for {
		typ, data, err := conn.Read(ctx)
		if err != nil {
			return
		}
		if err := conn.Write(ctx, typ, data); err != nil {
			return
		}
	}
}

// startEchoServer starts an HTTP test server that upgrades connections to
// WebSocket and echoes binary messages. Returns the server and its ws:// URL.
func startEchoServer(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(echoWSHandler))
	t.Cleanup(srv.Close)
	// Convert http://host:port to ws://host:port.
	wsURL := "ws" + srv.URL[len("http"):]
	return srv, wsURL
}

// startTLSEchoServer starts a TLS HTTP test server. Returns the server,
// its wss:// URL, and a tls.Config that trusts the server's certificate.
func startTLSEchoServer(t *testing.T) (*httptest.Server, string, *tls.Config) {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(echoWSHandler))
	t.Cleanup(srv.Close)
	wssURL := "wss" + srv.URL[len("https"):]

	certPool := x509.NewCertPool()
	certPool.AddCert(srv.Certificate())
	tlsCfg := &tls.Config{
		RootCAs: certPool,
	}
	return srv, wssURL, tlsCfg
}

// testLogger captures log messages for assertions.
type testLogger struct {
	mu       sync.Mutex
	messages []string
}

func (l *testLogger) Debug(msg string, _ ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.messages = append(l.messages, "DEBUG: "+msg)
}

func (l *testLogger) Info(msg string, _ ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.messages = append(l.messages, "INFO: "+msg)
}

func (l *testLogger) Error(_ error, msg string, _ ...any) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.messages = append(l.messages, "ERROR: "+msg)
}

func (l *testLogger) Messages() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	cp := make([]string, len(l.messages))
	copy(cp, l.messages)
	return cp
}

// --- Test: NewTunnelProxy creation ---

func TestNewTunnelProxy_ValidURL(t *testing.T) {
	_, wsURL := startEchoServer(t)

	tp, err := NewTunnelProxy(wsURL, "edge-token-123")
	require.NoError(t, err)
	require.NotNil(t, tp)
	defer func() { _ = tp.Close() }()

	// Addr() identifies this tunnel to SDK clients.
	addr := tp.Addr()
	assert.NotEmpty(t, addr)

	conn, err := tp.DialContext(t.Context())
	require.NoError(t, err)
	_ = conn.Close()
}

func TestNewTunnelProxy_EmptyURL(t *testing.T) {
	_, err := NewTunnelProxy("", "edge-token-123")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "gateway URL")
}

func TestNewTunnelProxy_InvalidURL(t *testing.T) {
	_, err := NewTunnelProxy("://bad-url", "edge-token-123")
	require.Error(t, err)
}

func TestNewTunnelProxy_WrongScheme(t *testing.T) {
	_, err := NewTunnelProxy("http://gateway.example.com", "edge-token-123")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "ws:// or wss://")
}

func TestNewTunnelProxy_RejectsCredentialBearingRemoteWS(t *testing.T) {
	_, err := NewTunnelProxy("ws://gateway.example.com/tunnel", "edge-token-123")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "wss://")
}

func TestNewTunnelProxy_EmptyHost(t *testing.T) {
	_, err := NewTunnelProxy("ws://", "edge-token-123")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "must include a host")
}

func TestNewTunnelProxy_EmptyEdgeToken(t *testing.T) {
	_, wsURL := startEchoServer(t)

	_, err := NewTunnelProxy(wsURL, "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "edge token")
}

func TestNewTunnelProxy_TokenNotInError(t *testing.T) {
	// Verify error messages do not leak the edge token.
	_, err := NewTunnelProxy("", "super-secret-token-abc")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "super-secret-token-abc")
}

// --- Test: Addr ---

func TestTunnelProxy_AddrIsProcessLocal(t *testing.T) {
	const targetEnv = "OPENSHELL_TEST_FOREIGN_TUNNEL_TARGET"
	if target := os.Getenv(targetEnv); target != "" {
		_, err := v1.NewClient(v1.Config{Address: target})
		require.ErrorContains(t, err, "another process")
		return
	}
	_, wsURL := startEchoServer(t)

	tp, err := NewTunnelProxy(wsURL, "tok")
	require.NoError(t, err)
	defer func() { _ = tp.Close() }()

	conn, err := net.DialTimeout("tcp", tp.Addr(), time.Second)
	if conn != nil {
		_ = conn.Close()
	}
	require.Error(t, err)

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestTunnelProxy_AddrIsProcessLocal$")
	cmd.Env = append(os.Environ(), targetEnv+"="+tp.Addr())
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s", output)
}

type tunnelHealthServer struct {
	pb.UnimplementedOpenShellServer
}

func (tunnelHealthServer) Health(context.Context, *pb.HealthRequest) (*pb.HealthResponse, error) {
	return &pb.HealthResponse{Status: pb.ServiceStatus_SERVICE_STATUS_HEALTHY}, nil
}

func TestTunnelProxy_GRPCClients(t *testing.T) {
	backend := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	pb.RegisterOpenShellServer(server, tunnelHealthServer{})
	go func() { _ = server.Serve(backend) }()
	t.Cleanup(server.Stop)

	edge := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie("CF_Authorization")
		if err != nil || cookie.Value != "test-edge" || r.Header.Get("cf-access-jwt-assertion") != cookie.Value {
			http.Error(w, "token required", http.StatusForbidden)
			return
		}
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.CloseNow() }()
		conn, err := backend.DialContext(r.Context())
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		stream := websocket.NetConn(r.Context(), ws, websocket.MessageBinary)
		go func() {
			_, _ = io.Copy(conn, stream)
			_ = conn.Close()
		}()
		_, _ = io.Copy(stream, conn)
	}))
	t.Cleanup(edge.Close)

	tp, err := NewTunnelProxy("ws"+edge.URL[len("http"):], "test-edge")
	require.NoError(t, err)
	t.Cleanup(func() { _ = tp.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	client, err := v1.NewClient(v1.Config{Address: "http://" + tp.Addr()})
	require.NoError(t, err)
	t.Cleanup(func() { _ = client.Close() })
	result, err := client.Health().Check(ctx)
	require.NoError(t, err)
	assert.True(t, result.Healthy)

	opts := []grpc.DialOption{grpc.WithTransportCredentials(insecure.NewCredentials()), nil}
	raw, err := tp.NewGRPCClient(opts[:1]...)
	require.NoError(t, err)
	t.Cleanup(func() { _ = raw.Close() })
	assert.Nil(t, opts[1], "the tunnel must not change shared dial options")
	reply, err := pb.NewOpenShellClient(raw).Health(ctx, &pb.HealthRequest{})
	require.NoError(t, err)
	assert.Equal(t, pb.ServiceStatus_SERVICE_STATUS_HEALTHY, reply.GetStatus())

	withoutDialer, err := grpc.NewClient(tp.Addr(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.NoError(t, err)
	t.Cleanup(func() { _ = withoutDialer.Close() })
	_, err = pb.NewOpenShellClient(withoutDialer).Health(ctx, &pb.HealthRequest{})
	require.ErrorContains(t, err, "empty target")
	assert.Equal(t, codes.Unavailable, status.Code(err))
}

func TestTunnelProxy_DialContext_CanceledAndClosed(t *testing.T) {
	_, wsURL := startEchoServer(t)
	tp, err := NewTunnelProxy(wsURL, "tok")
	require.NoError(t, err)
	t.Cleanup(func() { _ = tp.Close() })

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = tp.DialContext(ctx)
	require.ErrorIs(t, err, context.Canceled)

	other, err := NewTunnelProxy(wsURL, "other")
	require.NoError(t, err)
	t.Cleanup(func() { _ = other.Close() })
	assert.NotEqual(t, tp.Addr(), other.Addr())

	require.NoError(t, tp.Close())
	_, err = tp.DialContext(t.Context())
	require.ErrorIs(t, err, net.ErrClosed)
	_, err = tp.NewGRPCClient(grpc.WithTransportCredentials(insecure.NewCredentials()))
	require.Error(t, err)
	_, err = v1.NewClient(v1.Config{Address: tp.Addr()})
	require.Error(t, err)
	client, err := v1.NewClient(v1.Config{Address: other.Addr()})
	require.NoError(t, err)
	require.NoError(t, client.Close())
}

// --- Test: Close on unused proxy ---

func TestTunnelProxy_Close_Unused(t *testing.T) {
	_, wsURL := startEchoServer(t)

	tp, err := NewTunnelProxy(wsURL, "tok")
	require.NoError(t, err)

	// Close immediately without any connections should return nil.
	err = tp.Close()
	assert.NoError(t, err)
}

// --- Test: Close drains in-flight connections ---

func TestTunnelProxy_Close_DrainsInFlight(t *testing.T) {
	_, wsURL := startEchoServer(t)

	tp, err := NewTunnelProxy(wsURL, "tok", WithCloseTimeout(5*time.Second))
	require.NoError(t, err)

	// Establish a connection through the tunnel.
	conn, err := tp.DialContext(t.Context())
	require.NoError(t, err)

	// Send data through the tunnel and verify echo.
	testData := []byte("hello tunnel")
	_, err = conn.Write(testData)
	require.NoError(t, err)

	// Give the tunnel time to relay.
	time.Sleep(100 * time.Millisecond)

	// Close the client connection first so the bridge goroutine can drain.
	_ = conn.Close()

	// Now close the tunnel; should drain cleanly.
	err = tp.Close()
	assert.NoError(t, err)
}

// --- Test: Close force-closes after timeout ---

func TestTunnelProxy_Close_ForceClosesAfterTimeout(t *testing.T) {
	// Use a slow handler that holds connections open.
	slowHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		wsConn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
			InsecureSkipVerify: true,
		})
		if err != nil {
			return
		}
		defer func() { _ = wsConn.CloseNow() }()
		// Hold the connection open for a long time.
		ctx := r.Context()
		select {
		case <-ctx.Done():
		case <-time.After(30 * time.Second):
		}
	})
	srv := httptest.NewServer(slowHandler)
	defer srv.Close()
	wsURL := "ws" + srv.URL[len("http"):]

	// Use a very short close timeout and a logger to verify timeout logging.
	logger := &testLogger{}
	tp, err := NewTunnelProxy(wsURL, "tok", WithCloseTimeout(200*time.Millisecond), WithTunnelLogger(logger))
	require.NoError(t, err)

	// Establish a connection that will be held open by the slow handler.
	conn, err := tp.DialContext(t.Context())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	// Write something to trigger the WebSocket dial.
	_, _ = conn.Write([]byte("trigger"))

	// Give the tunnel time to establish the bridge.
	time.Sleep(100 * time.Millisecond)

	// Close should force-close after the short timeout, not hang.
	start := time.Now()
	err = tp.Close()
	elapsed := time.Since(start)

	// Should complete within a reasonable time (timeout + margin).
	assert.Less(t, elapsed, 2*time.Second, "Close should not hang beyond timeout")
	// err may or may not be nil depending on force-close; we don't assert on it.
	_ = err

	// Verify the timeout was logged.
	msgs := logger.Messages()
	assert.True(t, slices.Contains(msgs, "INFO: tunnel close timeout reached, force-closing"),
		"expected timeout log message, got: %v", msgs)
}

// --- Test: Concurrent Close is safe ---

func TestTunnelProxy_Close_ConcurrentSafe(t *testing.T) {
	_, wsURL := startEchoServer(t)

	tp, err := NewTunnelProxy(wsURL, "tok")
	require.NoError(t, err)

	// Call Close concurrently from multiple goroutines.
	var wg sync.WaitGroup
	errs := make([]error, 10)
	for i := range errs {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			errs[idx] = tp.Close()
		}(i)
	}
	wg.Wait()

	// All calls should succeed without panic.
	for _, e := range errs {
		assert.NoError(t, e)
	}
}

// --- Test: Goroutine cleanup ---

func TestTunnelProxy_GoroutineCleanup(t *testing.T) {
	_, wsURL := startEchoServer(t)

	// Record baseline goroutine count.
	runtime.GC()
	time.Sleep(50 * time.Millisecond)
	baseline := runtime.NumGoroutine()

	tp, err := NewTunnelProxy(wsURL, "tok")
	require.NoError(t, err)

	// Open several connections.
	conns := make([]net.Conn, 5)
	for i := range conns {
		c, err := tp.DialContext(t.Context())
		require.NoError(t, err)
		_, _ = fmt.Fprintf(c, "msg-%d", i)
		conns[i] = c
	}

	// Let bridges establish.
	time.Sleep(100 * time.Millisecond)

	// Close all client connections.
	for _, c := range conns {
		_ = c.Close()
	}

	// Close the tunnel.
	err = tp.Close()
	require.NoError(t, err)

	// Wait for goroutines to wind down.
	time.Sleep(200 * time.Millisecond)
	runtime.GC()

	// Goroutine count should return to near baseline.
	// Allow a small margin for runtime goroutines.
	final := runtime.NumGoroutine()
	assert.LessOrEqual(t, final, baseline+3,
		"goroutine leak: baseline=%d, final=%d", baseline, final)
}

// --- Test: Concurrent streams ---

func TestTunnelProxy_ConcurrentStreams(t *testing.T) {
	_, wsURL := startEchoServer(t)

	tp, err := NewTunnelProxy(wsURL, "tok")
	require.NoError(t, err)
	defer func() { _ = tp.Close() }()

	const streamCount = 10
	var wg sync.WaitGroup
	errs := make(chan error, streamCount)

	for i := range streamCount {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()

			conn, err := tp.DialContext(t.Context())
			if err != nil {
				errs <- fmt.Errorf("stream %d dial: %w", idx, err)
				return
			}
			defer func() { _ = conn.Close() }()

			msg := fmt.Sprintf("stream-%d-data", idx)
			_, err = conn.Write([]byte(msg))
			if err != nil {
				errs <- fmt.Errorf("stream %d write: %w", idx, err)
				return
			}

			// Read echo response.
			buf := make([]byte, len(msg))
			_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
			n, err := io.ReadFull(conn, buf)
			if err != nil {
				errs <- fmt.Errorf("stream %d read: %w (got %d bytes)", idx, err, n)
				return
			}

			if string(buf) != msg {
				errs <- fmt.Errorf("stream %d: expected %q, got %q", idx, msg, string(buf))
			}
		}(i)
	}

	wg.Wait()
	close(errs)

	for err := range errs {
		t.Error(err)
	}
}

// --- Test: TLS option ---

func TestTunnelProxy_TLSOption(t *testing.T) {
	_, wssURL, tlsCfg := startTLSEchoServer(t)

	tp, err := NewTunnelProxy(wssURL, "tok", WithTunnelTLS(tlsCfg))
	require.NoError(t, err)
	defer func() { _ = tp.Close() }()

	// Verify we can communicate through the TLS tunnel.
	conn, err := tp.DialContext(t.Context())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	msg := []byte("tls-echo-test")
	_, err = conn.Write(msg)
	require.NoError(t, err)

	buf := make([]byte, len(msg))
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err = io.ReadFull(conn, buf)
	require.NoError(t, err)
	assert.Equal(t, msg, buf)
}

// --- Test: Logger option ---

func TestTunnelProxy_LoggerOption(t *testing.T) {
	_, wsURL := startEchoServer(t)

	logger := &testLogger{}
	tp, err := NewTunnelProxy(wsURL, "tok", WithTunnelLogger(logger))
	require.NoError(t, err)

	// Open a connection to trigger log events.
	conn, err := tp.DialContext(t.Context())
	require.NoError(t, err)

	_, _ = conn.Write([]byte("log-test"))

	// Give the tunnel time to process.
	time.Sleep(200 * time.Millisecond)

	_ = conn.Close()

	err = tp.Close()
	require.NoError(t, err)

	// Logger should have received at least one message.
	msgs := logger.Messages()
	assert.NotEmpty(t, msgs, "logger should receive log events")
}

// --- Test: WithCloseTimeout option ---

func TestWithCloseTimeout(t *testing.T) {
	_, wsURL := startEchoServer(t)

	tp, err := NewTunnelProxy(wsURL, "tok", WithCloseTimeout(10*time.Second))
	require.NoError(t, err)
	defer func() { _ = tp.Close() }()

	// We can't directly inspect the config, but creation should succeed.
	assert.NotNil(t, tp)
}

// --- Test: Data flows through the tunnel ---

func TestTunnelProxy_DataRoundTrip(t *testing.T) {
	_, wsURL := startEchoServer(t)

	tp, err := NewTunnelProxy(wsURL, "tok")
	require.NoError(t, err)
	defer func() { _ = tp.Close() }()

	conn, err := tp.DialContext(t.Context())
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	// Send data and verify round-trip through the WebSocket echo server.
	msg := []byte("round-trip-payload-12345")
	_, err = conn.Write(msg)
	require.NoError(t, err)

	buf := make([]byte, len(msg))
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, err = io.ReadFull(conn, buf)
	require.NoError(t, err)

	assert.Equal(t, msg, buf)
}
