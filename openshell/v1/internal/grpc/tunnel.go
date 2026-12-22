// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package grpc

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"slices"
	"sync"

	"google.golang.org/grpc"
)

const tunnelPrefix = "passthrough://openshell-edge/?id="

type tunnelDialer = func(context.Context) (net.Conn, error)

var tunnelDialers sync.Map // map[gRPC target]tunnelDialer

// RegisterTunnel makes a tunnel dialable by SDK clients in this process.
func RegisterTunnel(dial tunnelDialer) (target string, unregister func()) {
	// The ID identifies the registry entry. With an empty endpoint,
	// grpc-go's passthrough resolver rejects a dial without a custom dialer.
	target = tunnelPrefix + rand.Text()
	tunnelDialers.Store(target, dial)
	return target, func() { tunnelDialers.Delete(target) }
}

// NewTunnelClient connects a gRPC client to a tunnel in this process.
func NewTunnelClient(target string, opts ...grpc.DialOption) (*grpc.ClientConn, error) {
	dial, ok := tunnelDialers.Load(target)
	if !ok {
		return nil, errors.New("edge tunnel is closed or belongs to another process")
	}
	opts = append(slices.Clone(opts), grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		return dial.(tunnelDialer)(ctx)
	}))
	// Keep the former loopback host as the default authority for inner TLS.
	return grpc.NewClient("passthrough:///127.0.0.1", opts...)
}
