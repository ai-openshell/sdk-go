// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package types

// SandboxUpdate specifies replacements for a stopped sandbox's workload and user metadata.
// Nil fields leave the corresponding value unchanged.
type SandboxUpdate struct {
	// Image, when set, must be a nonempty OCI workload image reference.
	Image *string
	// Command replaces the workload argv. An empty slice restores the image default.
	Command []string
	// Environment replaces sandbox-level overrides. An empty map clears them.
	Environment map[string]string
	// Labels and Annotations replace user metadata, preserving gateway-owned keys.
	// An empty map clears the corresponding user metadata.
	Labels      map[string]string
	Annotations map[string]string
	// ExpectedResourceVersion is the required nonzero version read from the sandbox.
	ExpectedResourceVersion uint64
	// RequestID is an optional nonzero UUID for durable at-most-once admission.
	RequestID string
}
