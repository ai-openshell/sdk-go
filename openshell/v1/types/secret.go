// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package types

import "time"

// Secret is workspace-scoped secret metadata. Secret values are never
// returned by update responses.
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
	ValueUpdatedAt    time.Time
}

// SecretRefreshUse describes how a secret may be used as provider refresh
// material. It is fixed when the secret is created.
type SecretRefreshUse struct {
	AllowedEndpoints []string
}

// SecretUpdate describes a partial secret update. Nil pointer fields are left
// unchanged. A non-nil empty Labels map removes all labels.
type SecretUpdate struct {
	Value       *string
	Description *string
	Labels      map[string]string
	// ExpectedResourceVersion enables optimistic concurrency when nonzero.
	// Zero skips the resource version check.
	ExpectedResourceVersion uint64
	// RequestID optionally supplies a nonzero, hyphenated UUID for durable
	// at-most-once admission. Reusing it with the same payload replays the
	// successful result for 24 hours; reusing it with a different payload
	// returns a conflict.
	RequestID string
}
