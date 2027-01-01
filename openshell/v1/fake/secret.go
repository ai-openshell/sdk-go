// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	v1 "github.com/ai-openshell/sdk-go/openshell/v1"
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

	// mu is held from read to write, so that changes to a stored secret do
	// not overwrite each other.
	mu sync.Mutex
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
		// The store uses a key prefix, so verify the exact fixture workspace.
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

func (c *fakeSecretClient) Update(_ context.Context, workspace, name string, update *types.SecretUpdate) (*types.Secret, error) {
	if c.closedFunc() {
		return nil, &types.StatusError{Code: types.ErrorUnavailable, Message: "client is closed"}
	}
	if update == nil {
		return nil, &types.StatusError{Code: types.ErrorInvalidArgument, Message: "secret update must not be nil"}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	secret, err := c.store.Get(workspace, name)
	if err != nil {
		return nil, err
	}
	if err := checkResourceVersion("secret", name, update.ExpectedResourceVersion, secret.ResourceVersion); err != nil {
		return nil, err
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

func (c *fakeSecretClient) Create(_ context.Context, workspace string, secret *types.SecretCreate) (*types.Secret, error) {
	if c.closedFunc() {
		return nil, &types.StatusError{Code: types.ErrorUnavailable, Message: "client is closed"}
	}
	if secret == nil {
		return nil, &types.StatusError{Code: types.ErrorInvalidArgument, Message: "secret must not be nil"}
	}
	if secret.Name == "" {
		return nil, &types.StatusError{Code: types.ErrorInvalidArgument, Message: "secret name is required"}
	}
	if secret.Value == "" {
		return nil, &types.StatusError{Code: types.ErrorInvalidArgument, Message: "secret value must not be empty"}
	}
	var endpoints []string
	if secret.RefreshUse != nil {
		normalized, err := normalizeAllowedEndpoints(secret.RefreshUse.AllowedEndpoints)
		if err != nil {
			return nil, err
		}
		endpoints = normalized
	}

	now := time.Now().UTC()
	stored := &types.Secret{
		ID:              fmt.Sprintf("secret-%s-%s-%d", workspace, secret.Name, now.UnixNano()),
		Name:            secret.Name,
		CreatedAt:       now,
		Labels:          copyStringMap(secret.Labels),
		ResourceVersion: 1,
		Workspace:       workspace,
		Description:     secret.Description,
		ValueUpdatedAt:  now,
	}
	if secret.RefreshUse != nil {
		stored.RefreshUse = &types.SecretRefreshUse{AllowedEndpoints: endpoints}
	}
	return c.store.Create(workspace, stored)
}

func (c *fakeSecretClient) Get(_ context.Context, workspace, name string) (*types.Secret, error) {
	if c.closedFunc() {
		return nil, &types.StatusError{Code: types.ErrorUnavailable, Message: "client is closed"}
	}
	return c.store.Get(workspace, name)
}

// Delete removes a secret. Unlike the gateway, the fake does not track which
// provider refreshes reference a secret, so it never refuses a delete.
func (c *fakeSecretClient) Delete(_ context.Context, workspace, name string, opts ...v1.DeleteOptions) (*types.DeletionResult, error) {
	if c.closedFunc() {
		return nil, &types.StatusError{Code: types.ErrorUnavailable, Message: "client is closed"}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	_, existed := c.store.DeleteAndGet(workspace, name)
	return deletionResult(existed, "", opts)
}

const (
	maxAllowedEndpoints = 16
	maxEndpointLen      = 2048
)

// normalizeAllowedEndpoints applies the gateway's rules for a refresh-use
// secret's token endpoints: 1 to 16 absolute URLs, https or http for a
// loopback host, no user information, query or fragment. Like the gateway it
// stores them with a lower-case scheme and host, no default port and a
// non-empty path, deduplicated and sorted.
func normalizeAllowedEndpoints(endpoints []string) ([]string, error) {
	invalid := func(format string, args ...any) error {
		return &types.StatusError{Code: types.ErrorInvalidArgument, Message: fmt.Sprintf(format, args...)}
	}
	if len(endpoints) == 0 {
		return nil, invalid("refresh_use.allowed_endpoints must name at least one token endpoint; omit refresh_use for a reveal-only secret")
	}
	if len(endpoints) > maxAllowedEndpoints {
		return nil, invalid("allowed_endpoints exceeds maximum entries (%d > %d)", len(endpoints), maxAllowedEndpoints)
	}
	normalized := make([]string, 0, len(endpoints))
	for i, raw := range endpoints {
		if len(raw) > maxEndpointLen {
			return nil, invalid("allowed_endpoints entry exceeds maximum length (%d > %d)", len(raw), maxEndpointLen)
		}
		endpoint, reason := normalizeTokenEndpoint(raw)
		if reason != "" {
			return nil, invalid("allowed_endpoints[%d] %s", i, reason)
		}
		normalized = append(normalized, endpoint)
	}
	slices.Sort(normalized)
	return slices.Compact(normalized), nil
}

func normalizeTokenEndpoint(raw string) (string, string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || !u.IsAbs() || u.Opaque != "" {
		return "", "must be an absolute URL"
	}
	host := strings.ToLower(u.Hostname())
	if host == "" {
		return "", "must include a host"
	}
	scheme := strings.ToLower(u.Scheme)
	loopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if scheme != "https" && (scheme != "http" || !loopback) {
		return "", "must use https, or http for a loopback host"
	}
	if u.User != nil {
		return "", "must not include user information"
	}
	if u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.Contains(raw, "#") {
		return "", "must not include a query or fragment"
	}
	port := u.Port()
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		port = ""
	}
	hostport := host
	if strings.Contains(host, ":") {
		hostport = "[" + host + "]"
	}
	if port != "" {
		hostport = net.JoinHostPort(host, port)
	}
	path := u.EscapedPath()
	if path == "" {
		path = "/"
	}
	return scheme + "://" + hostport + path, ""
}
