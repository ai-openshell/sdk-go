// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"context"

	v1 "github.com/ai-openshell/sdk-go/openshell/v1"
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
)

type fakeSandboxUpdatesClient struct {
	closedFunc func() bool
}

// UpdateSandbox returns Unimplemented because updates require a compute driver.
func (c *fakeSandboxUpdatesClient) UpdateSandbox(_ context.Context, _, _ string, _ types.SandboxUpdate) (*types.Sandbox, error) {
	if c.closedFunc() {
		return nil, &types.StatusError{Code: types.ErrorUnavailable, Message: "client is closed"}
	}
	return nil, &types.StatusError{Code: types.ErrorUnimplemented, Message: "UpdateSandbox is not supported by the fake client"}
}

var _ v1.SandboxUpdatesInterface = (*fakeSandboxUpdatesClient)(nil)
