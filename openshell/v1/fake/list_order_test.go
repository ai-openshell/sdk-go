// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"fmt"
	"testing"
	"time"

	v1 "github.com/ai-openshell/sdk-go/openshell/v1"
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// listByPage makes a new List call for every page, passing on the previous
// page token, and returns the names in the order they arrived.
func listByPage[T any](t *testing.T, list func(v1.ListOptions) (*v1.Pager[T], error), name func(T) string) []string {
	t.Helper()
	var names []string
	options := v1.ListOptions{PageSize: 5, AllWorkspaces: true}
	for {
		pager, err := list(options)
		require.NoError(t, err)
		page, err := pager.NextPage(t.Context())
		require.NoError(t, err)
		for _, item := range page.Items {
			names = append(names, name(item))
		}
		if page.NextPageToken == "" {
			return names
		}
		options.PageToken = page.NextPageToken
	}
}

func TestFakeListOrderMatchesGateway(t *testing.T) {
	client := NewClient()
	created := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	// Two objects share each creation time, and newer objects have lower names,
	// so the expected order needs both the creation time and the name.
	const count = 20
	want := make([]string, count)
	for i := range count {
		name := fmt.Sprintf("item-%02d", i)
		age := (count - 1 - i) / 2
		want[2*age+i%2] = name
		createdAt := created.Add(time.Duration(age) * time.Minute)
		client.AddSandbox("team-a", &types.Sandbox{Name: name, CreatedAt: createdAt})
		client.AddProvider("team-a", &types.Provider{Name: name, CreatedAt: createdAt})
		client.AddWorkspace(&types.Workspace{Name: name, CreatedAt: createdAt})
		client.AddMember("team-a", &types.WorkspaceMember{PrincipalSubject: name, CreatedAt: createdAt})
	}

	t.Run("sandboxes", func(t *testing.T) {
		assert.Equal(t, want, listByPage(t, func(o v1.ListOptions) (*v1.Pager[*types.Sandbox], error) {
			return client.Sandboxes().List("", o)
		}, sandboxName))
	})
	t.Run("providers", func(t *testing.T) {
		assert.Equal(t, want, listByPage(t, func(o v1.ListOptions) (*v1.Pager[*types.Provider], error) {
			return client.Providers().List("", o)
		}, providerName))
	})
	t.Run("workspaces", func(t *testing.T) {
		assert.Equal(t, want, listByPage(t, func(o v1.ListOptions) (*v1.Pager[*types.Workspace], error) {
			return client.Workspaces().List(o)
		}, workspaceName))
	})
	t.Run("members", func(t *testing.T) {
		assert.Equal(t, want, listByPage(t, func(o v1.ListOptions) (*v1.Pager[*types.WorkspaceMember], error) {
			return client.Workspaces().ListMembers("team-a", o)
		}, memberName))
	})
}

func TestFakeListOrderAcrossWorkspaces(t *testing.T) {
	client := NewClient()
	const count = 20
	want := make([]string, count)
	for i := range count {
		want[i] = fmt.Sprintf("id-%02d", i)
		workspace := fmt.Sprintf("team-%02d", i)
		client.AddSandbox(workspace, &types.Sandbox{ID: want[i], Name: "same"})
		client.AddProvider(workspace, &types.Provider{ID: want[i], Name: "same"})
	}

	assert.Equal(t, want, listByPage(t, func(o v1.ListOptions) (*v1.Pager[*types.Sandbox], error) {
		return client.Sandboxes().List("", o)
	}, func(sb *types.Sandbox) string { return sb.ID }))
	assert.Equal(t, want, listByPage(t, func(o v1.ListOptions) (*v1.Pager[*types.Provider], error) {
		return client.Providers().List("", o)
	}, func(p *types.Provider) string { return p.ID }))
}
