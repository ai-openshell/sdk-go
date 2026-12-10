// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package types

import "time"

// Secret is workspace-scoped secret metadata. The gateway never returns a
// secret's value: not from Create, Get or Update.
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
// material. It is set when the secret is created. Only an mTLS operator can
// change it afterwards (SetSecretRefreshUse), which this SDK does not wrap.
type SecretRefreshUse struct {
	// AllowedEndpoints lists the token endpoints the value may be sent to
	// during a refresh.
	AllowedEndpoints []string
}

// SecretCreate describes a new workspace secret.
type SecretCreate struct {
	Name        string
	Description string
	// Value is the secret value. The gateway requires it to be non-empty.
	Value string
	// RefreshUse allows provider refresh to use the value. Nil creates a
	// reveal-only secret, which no refresh can reference.
	RefreshUse *SecretRefreshUse
	Labels     map[string]string
	// RequestID is an optional nonzero UUID for at-most-once admission.
	RequestID string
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
