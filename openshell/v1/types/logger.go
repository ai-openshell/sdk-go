// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package types

// Logger defines structured logging for the SDK. Compatible with logr.Logger
// and slog.Logger adapters. Implementations must support concurrent calls.
// Unary RPCs emit one completion with method, total duration, final status, and
// attempt count. Completions use Error only for Unavailable, Internal, Unknown,
// DeadlineExceeded and DataLoss; success and statuses that mean the gateway
// answered the request (NotFound, AlreadyExists, FailedPrecondition, Canceled
// and the like) use Debug. Scheduled retries use Debug
// with method, upcoming attempt, and delay. Unary failure diagnostics contain
// only a sanitized status code as the error argument and omit bodies,
// credentials, auth metadata, and raw server errors. Token refresh logging
// follows the auth provider's configuration. Stream lifecycle and global gRPC
// logging are outside this contract.
type Logger interface {
	Debug(msg string, keysAndValues ...any)
	Info(msg string, keysAndValues ...any)
	Error(err error, msg string, keysAndValues ...any)
}
