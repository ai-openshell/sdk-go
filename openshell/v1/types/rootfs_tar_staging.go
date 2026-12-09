// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package types

import "time"

// RootfsTarStaging describes a gateway-issued staging slot for a local rootfs tar archive.
type RootfsTarStaging struct {
	// StagingToken is the opaque, single-use token for the driver config on sandbox creation.
	StagingToken string
	// UploadPath is the absolute archive path on the gateway's filesystem.
	UploadPath string
	// MaxBytes is the driver's archive size limit in bytes. Zero means no driver size limit.
	MaxBytes uint64
	// ExpiresAt is the slot's expiry in UTC. A missing or invalid timestamp becomes the zero time.
	ExpiresAt time.Time
}
