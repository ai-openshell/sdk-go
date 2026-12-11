// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"slices"

	v1 "github.com/ai-openshell/sdk-go/openshell/v1"
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
)

func secretName(secret *types.Secret) string {
	return secret.Name
}

func copySecret(secret *types.Secret) *types.Secret {
	copied := *secret
	copied.Labels = copyStringMap(secret.Labels)
	copied.Annotations = copyStringMap(secret.Annotations)
	if secret.DeletionTimestamp != nil {
		timestamp := *secret.DeletionTimestamp
		copied.DeletionTimestamp = &timestamp
	}
	if secret.RefreshUse != nil {
		copied.RefreshUse = &types.SecretRefreshUse{
			AllowedEndpoints: slices.Clone(secret.RefreshUse.AllowedEndpoints),
		}
	}
	return &copied
}

type fakeSecretClient struct {
	store      *objectStore[*types.Secret]
	closedFunc func() bool
}

func newFakeSecretClient(store *objectStore[*types.Secret], closedFunc func() bool) *fakeSecretClient {
	return &fakeSecretClient{store: store, closedFunc: closedFunc}
}

func (c *fakeSecretClient) List(workspace string, opts ...v1.ListOptions) (*v1.Pager[*types.Secret], error) {
	if c.closedFunc() {
		return nil, &types.StatusError{Code: types.ErrorUnavailable, Message: "client is closed"}
	}
	var options v1.ListOptions
	if len(opts) > 0 {
		options = opts[0]
	}
	if workspace == "" || options.AllWorkspaces {
		return nil, &types.StatusError{Code: types.ErrorInvalidArgument, Message: "a named workspace is required"}
	}
	selector, err := parseSimpleLabelSelector(options.LabelSelector)
	if err != nil {
		return nil, err
	}
	secrets := slices.DeleteFunc(c.store.List(workspace), func(secret *types.Secret) bool {
		if secret.Workspace != workspace {
			return true
		}
		for key, value := range selector {
			if actual, ok := secret.Labels[key]; !ok || actual != value {
				return true
			}
		}
		return false
	})
	slices.SortFunc(secrets, func(a, b *types.Secret) int {
		if order := a.CreatedAt.Compare(b.CreatedAt); order != 0 {
			return order
		}
		return cmp.Compare(a.Name, b.Name)
	})

	query := fmt.Sprintf("ListSecrets %q %q", workspace, options.LabelSelector)
	tokenPrefix := fmt.Sprintf("%x:", sha256.Sum256([]byte(query)))
	return newScopedSlicePager(secrets, min(options.PageSize, 1000), options.PageToken, tokenPrefix, c.checkPage)
}

func (c *fakeSecretClient) ListAll(ctx context.Context, workspace string, opts ...v1.ListOptions) ([]*types.Secret, error) {
	pager, err := c.List(workspace, opts...)
	if err != nil {
		return nil, err
	}
	return pager.All(ctx)
}

func (c *fakeSecretClient) checkPage(ctx context.Context) error {
	switch ctx.Err() {
	case context.Canceled:
		return &types.StatusError{Code: types.ErrorCancelled, Message: context.Canceled.Error()}
	case context.DeadlineExceeded:
		return &types.StatusError{Code: types.ErrorDeadlineExceeded, Message: context.DeadlineExceeded.Error()}
	}
	if c.closedFunc() {
		return &types.StatusError{Code: types.ErrorUnavailable, Message: "client is closed"}
	}
	return nil
}
