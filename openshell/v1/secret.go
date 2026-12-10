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

// SecretCreate describes a new workspace secret.
type SecretCreate = types.SecretCreate

// SecretInterface defines operations on workspace secrets. No method returns
// a secret's value.
type SecretInterface interface {
	Create(ctx context.Context, workspace string, secret *SecretCreate) (*Secret, error)
	Get(ctx context.Context, workspace, name string) (*Secret, error)
	Update(ctx context.Context, workspace, name string, update *SecretUpdate) (*Secret, error)
	// Delete removes a secret. The gateway refuses it while a provider
	// refresh still references the secret.
	Delete(ctx context.Context, workspace, name string, opts ...DeleteOptions) (*DeletionResult, error)
}
