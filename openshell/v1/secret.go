// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
)

// Secret is the metadata of a workspace secret.
type Secret = types.Secret

// SecretRefreshUse describes which endpoints may receive a secret during provider refresh.
type SecretRefreshUse = types.SecretRefreshUse

// SecretInterface provides access to workspace secret metadata.
type SecretInterface interface {
	// List returns a lazy pager for a named workspace. AllWorkspaces is invalid.
	List(workspace string, opts ...ListOptions) (*Pager[*Secret], error)
	// ListAll collects all remaining pages of metadata for a named workspace.
	ListAll(ctx context.Context, workspace string, opts ...ListOptions) ([]*Secret, error)
}
