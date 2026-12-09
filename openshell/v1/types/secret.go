// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package types

import "time"

// Secret is the metadata of a workspace secret. It contains no secret value.
type Secret struct {
	ID                string
	Name              string
	CreatedAt         time.Time
	Labels            map[string]string
	Annotations       map[string]string
	ResourceVersion   uint64
	Workspace         string
	DeletionTimestamp *time.Time
	Description       string
	RefreshUse        *SecretRefreshUse
	ValueUpdateTime   time.Time
}

// SecretRefreshUse describes the token endpoints allowed to receive a secret
// during provider refresh.
type SecretRefreshUse struct {
	AllowedEndpoints []string
}
