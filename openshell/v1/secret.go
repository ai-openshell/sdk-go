// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
)

// Secret is workspace-scoped secret metadata.
type Secret = types.Secret

// SecretRefreshUse describes how a secret may be used as provider refresh material.
type SecretRefreshUse = types.SecretRefreshUse

// SecretUpdate describes a partial secret update.
type SecretUpdate = types.SecretUpdate

// SecretInterface defines operations for updating workspace secrets.
type SecretInterface interface {
	Update(ctx context.Context, workspace, name string, update *SecretUpdate) (*Secret, error)
}
