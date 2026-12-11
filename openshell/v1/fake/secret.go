// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"context"
	"fmt"
	"time"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
)

func secretName(secret *types.Secret) string {
	return secret.Name
}

func copySecret(secret *types.Secret) *types.Secret {
	if secret == nil {
		return nil
	}
	result := *secret
	result.Labels = copyStringMap(secret.Labels)
	result.Annotations = copyStringMap(secret.Annotations)
	if secret.DeletionTimestamp != nil {
		deletionTimestamp := *secret.DeletionTimestamp
		result.DeletionTimestamp = &deletionTimestamp
	}
	if secret.RefreshUse != nil {
		result.RefreshUse = &types.SecretRefreshUse{
			AllowedEndpoints: append([]string(nil), secret.RefreshUse.AllowedEndpoints...),
		}
	}
	return &result
}

type fakeSecretClient struct {
	store      *objectStore[*types.Secret]
	closedFunc func() bool
}

func newFakeSecretClient(store *objectStore[*types.Secret], closedFunc func() bool) *fakeSecretClient {
	return &fakeSecretClient{store: store, closedFunc: closedFunc}
}

func (c *fakeSecretClient) Update(_ context.Context, workspace, name string, update *types.SecretUpdate) (*types.Secret, error) {
	if c.closedFunc() {
		return nil, &types.StatusError{Code: types.ErrorUnavailable, Message: "client is closed"}
	}
	if update == nil {
		return nil, &types.StatusError{Code: types.ErrorInvalidArgument, Message: "secret update must not be nil"}
	}

	secret, err := c.store.Get(workspace, name)
	if err != nil {
		return nil, err
	}
	if update.ExpectedResourceVersion != 0 && update.ExpectedResourceVersion != secret.ResourceVersion {
		return nil, &types.StatusError{
			Code:    types.ErrorConflict,
			Message: fmt.Sprintf("secret %q resource version does not match", name),
		}
	}
	if update.Value == nil && update.Description == nil && update.Labels == nil {
		return secret, nil
	}
	if update.Value != nil {
		if *update.Value == "" {
			return nil, &types.StatusError{Code: types.ErrorInvalidArgument, Message: "secret value must not be empty"}
		}
		secret.ValueUpdatedAt = time.Now().UTC()
	}
	if update.Description != nil {
		secret.Description = *update.Description
	}
	if update.Labels != nil {
		secret.Labels = copyStringMap(update.Labels)
	}
	secret.ResourceVersion++
	return c.store.Update(workspace, secret)
}
