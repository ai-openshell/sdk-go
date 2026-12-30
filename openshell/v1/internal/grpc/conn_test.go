// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package grpc

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"
)

func TestNewConnectionHTTPSchemeUsesPlaintext(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = lis.Close() }()

	srv := grpc.NewServer()
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	conn, err := NewConnection("http://"+lis.Addr().String(), nil, nil)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
}

func TestNewConnectionHTTPSSchemeUsesTLS(t *testing.T) {
	conn, err := NewConnection("https://127.0.0.1:1", nil, nil)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
}

func TestNewConnectionNoSchemeUsesTLS(t *testing.T) {
	conn, err := NewConnection("127.0.0.1:1", nil, nil)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
}

func TestNewConnectionInsecureTLSConfig(t *testing.T) {
	conn, err := NewConnection("127.0.0.1:1", &TLSParams{Insecure: true}, nil)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
}

func TestNewConnectionHTTPWithSecureAuthRejects(t *testing.T) {
	auth := &testTokenAuth{token: "dev-token", requireSecurity: true}
	_, err := NewConnection("http://127.0.0.1:1", nil, auth)
	require.Error(t, err)
}

func TestNewConnectionHTTPWithInsecureAuth(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = lis.Close() }()

	srv := grpc.NewServer(grpc.Creds(insecure.NewCredentials()))
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	auth := &testTokenAuth{token: "dev-token", requireSecurity: false}
	conn, err := NewConnection("http://"+lis.Addr().String(), nil, auth)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
}

func TestNewConnectionHTTPWithTLSParamsRejects(t *testing.T) {
	_, err := NewConnection("http://127.0.0.1:1", &TLSParams{CAFile: "/some/ca.pem"}, nil)
	require.Error(t, err)
	require.Contains(t, err.Error(), "TLS parameters")
}

func TestNewConnectionHTTPWithEmptyTLSParamsAllowed(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = lis.Close() }()

	srv := grpc.NewServer()
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	conn, err := NewConnection("http://"+lis.Addr().String(), &TLSParams{}, nil)
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()
}

type testTokenAuth struct {
	token           string
	requireSecurity bool
}

func (a *testTokenAuth) GetRequestMetadata(_ context.Context, _ ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer " + a.token}, nil
}

func (a *testTokenAuth) RequireTransportSecurity() bool {
	return a.requireSecurity
}

func TestNewConnectionDialedAddress(t *testing.T) {
	for address, want := range map[string]string{
		"http://192.0.2.1":                "192.0.2.1:80",
		"http://192.0.2.1/":               "192.0.2.1:80",
		"http://[2001:db8::1]":            "[2001:db8::1]:80",
		"http://192.0.2.1:8080":           "192.0.2.1:8080",
		"http://192.0.2.1:8080/":          "192.0.2.1:8080",
		"https://192.0.2.1":               "192.0.2.1:443",
		"https://192.0.2.1/":              "192.0.2.1:443",
		"https://192.0.2.1:8443/":         "192.0.2.1:8443",
		"192.0.2.1":                       "192.0.2.1:443",
		"192.0.2.1:8443":                  "192.0.2.1:8443",
		"http://unix:///tmp/gateway.sock": "unix:///tmp/gateway.sock",
	} {
		t.Run(address, func(t *testing.T) {
			dialed := make(chan string, 1)
			conn, err := NewConnection(address, nil, nil, grpc.WithContextDialer(func(_ context.Context, addr string) (net.Conn, error) {
				select {
				case dialed <- addr:
				default:
				}
				return nil, errors.New("not dialing")
			}))
			require.NoError(t, err)
			defer func() { _ = conn.Close() }()

			conn.Connect()
			select {
			case got := <-dialed:
				assert.Equal(t, want, got)
			case <-time.After(5 * time.Second):
				t.Fatal("nothing was dialed")
			}
		})
	}
}

// The default port stays out of :authority, so host rules in a proxy that
// match the plain host keep working.
func TestNewConnectionDefaultPortKeepsAuthority(t *testing.T) {
	authority := make(chan []string, 1)
	srv := grpc.NewServer(grpc.UnknownServiceHandler(func(_ any, stream grpc.ServerStream) error {
		md, _ := metadata.FromIncomingContext(stream.Context())
		authority <- md.Get(":authority")
		return nil
	}))
	lis := bufconn.Listen(64 * 1024)
	go func() { _ = srv.Serve(lis) }()
	defer srv.Stop()

	conn, err := NewConnection("http://192.0.2.1", nil, nil, grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return lis.DialContext(ctx)
	}))
	require.NoError(t, err)
	defer func() { _ = conn.Close() }()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	stream, err := conn.NewStream(ctx, &grpc.StreamDesc{ServerStreams: true}, "/test.Service/Method")
	require.NoError(t, err)
	require.NoError(t, stream.CloseSend())
	select {
	case got := <-authority:
		assert.Equal(t, []string{"192.0.2.1"}, got)
	case <-ctx.Done():
		t.Fatal("the server never saw the call")
	}
}
