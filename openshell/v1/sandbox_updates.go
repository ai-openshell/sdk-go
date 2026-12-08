// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
)

// SandboxUpdate specifies the replacements to apply to a stopped sandbox.
type SandboxUpdate = types.SandboxUpdate

// SandboxUpdatesInterface defines operations for updating stopped sandboxes.
type SandboxUpdatesInterface interface {
	// UpdateSandbox updates an existing sandbox in the named workspace and returns the updated sandbox.
	UpdateSandbox(ctx context.Context, workspace, name string, update SandboxUpdate) (*Sandbox, error)
}
