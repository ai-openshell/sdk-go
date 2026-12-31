// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"fmt"

	v1 "github.com/ai-openshell/sdk-go/openshell/v1"
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
)

func deletionResult(existed bool, sandboxID string, opts []v1.DeleteOptions) (*types.DeletionResult, error) {
	if existed {
		return &types.DeletionResult{Outcome: types.DeletionCompleted, SandboxID: sandboxID}, nil
	}
	if len(opts) > 0 && opts[0].AllowMissing {
		return &types.DeletionResult{Outcome: types.DeletionAlreadyAbsent}, nil
	}
	return nil, &types.StatusError{Code: types.ErrorNotFound, Message: "target not found"}
}

// checkResourceVersion returns Conflict when expected is set and is not the
// current version. Like the gateway, it treats zero as no expectation.
func checkResourceVersion(kind, name string, expected, current uint64) error {
	if expected == 0 || expected == current {
		return nil
	}
	return &types.StatusError{
		Code:    types.ErrorConflict,
		Message: fmt.Sprintf("%s %q resource version does not match", kind, name),
	}
}
