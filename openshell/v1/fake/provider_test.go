// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package fake

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
)

// helper to build a minimal fake provider client for testing.
func newTestProviderClient() *fakeProviderClient {
	store := newobjectStore(providerName, copyProvider)
	return newFakeProviderClient(store, func() bool { return false })
}

// --- T015: Provider CRUD tests ---

func TestProvider_Create(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	p := &types.Provider{
		Name: "openai",
		Type: "openai",
		Spec: types.ProviderSpec{
			Credentials: map[string]string{"api_key": "sk-test"},
			Config:      map[string]string{"model": "gpt-4"},
		},
	}

	result, err := pc.Create(ctx, "default", p)
	require.NoError(t, err)
	assert.Equal(t, "openai", result.Name)
	assert.Equal(t, "openai", result.Type)
	assert.Equal(t, "sk-test", result.Spec.Credentials["api_key"])
	assert.NotZero(t, result.CreatedAt)
	assert.Equal(t, uint64(1), result.ResourceVersion)
}

func TestProvider_Create_AlreadyExists(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	p := &types.Provider{Name: "openai", Type: "openai"}
	_, err := pc.Create(ctx, "default", p)
	require.NoError(t, err)

	_, err = pc.Create(ctx, "default", p)
	require.Error(t, err)
	assert.True(t, types.IsAlreadyExists(err))
}

func TestProvider_Get(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	_, _ = pc.Create(ctx, "default", &types.Provider{Name: "openai", Type: "openai"})

	got, err := pc.Get(ctx, "default", "openai")
	require.NoError(t, err)
	assert.Equal(t, "openai", got.Name)
}

func TestProvider_Get_NotFound(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	_, err := pc.Get(ctx, "default", "nonexistent")
	require.Error(t, err)
	assert.True(t, types.IsNotFound(err))
}

func TestProvider_List_Empty(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	list, err := pc.ListAll(ctx, "default")
	require.NoError(t, err)
	assert.Empty(t, list)
}

func TestProvider_List(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	_, _ = pc.Create(ctx, "default", &types.Provider{Name: "openai", Type: "openai"})
	_, _ = pc.Create(ctx, "default", &types.Provider{Name: "anthropic", Type: "anthropic"})

	list, err := pc.ListAll(ctx, "default")
	require.NoError(t, err)
	assert.Len(t, list, 2)
}

func TestProvider_ListFiltersByLabelSelector(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	_, _ = pc.Create(ctx, "default", &types.Provider{
		Name: "openai", Type: "openai",
		Labels: map[string]string{"team": "runtime", "env": "dev"},
	})
	_, _ = pc.Create(ctx, "default", &types.Provider{
		Name: "anthropic", Type: "anthropic",
		Labels: map[string]string{"team": "runtime", "env": "prod"},
	})
	_, _ = pc.Create(ctx, "default", &types.Provider{Name: "gitlab", Type: "gitlab"})
	_, _ = pc.Create(ctx, "other", &types.Provider{
		Name: "github", Type: "github",
		Labels: map[string]string{"team": "runtime", "env": "dev"},
	})

	list, err := pc.ListAll(ctx, "default", types.ListOptions{LabelSelector: "team=runtime,env=dev"})
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, "openai", list[0].Name)

	list, err = pc.ListAll(ctx, "", types.ListOptions{AllWorkspaces: true, LabelSelector: "env=dev"})
	require.NoError(t, err)
	names := make([]string, 0, len(list))
	for _, p := range list {
		names = append(names, p.Name)
	}
	assert.ElementsMatch(t, []string{"openai", "github"}, names)

	_, err = pc.ListAll(ctx, "default", types.ListOptions{LabelSelector: "invalid"})
	require.Error(t, err)
	assert.True(t, types.IsInvalidArgument(err))
}

func TestProvider_Update(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	_, _ = pc.Create(ctx, "default", &types.Provider{
		Name: "openai",
		Type: "openai",
		Spec: types.ProviderSpec{Config: map[string]string{"model": "gpt-3.5"}},
	})

	updated, err := pc.Update(ctx, "default", &types.Provider{
		Name: "openai",
		Type: "openai",
		Spec: types.ProviderSpec{Config: map[string]string{"model": "gpt-4"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "gpt-4", updated.Spec.Config["model"])
	assert.Equal(t, uint64(2), updated.ResourceVersion)
}

func TestProvider_Update_RejectsStaleResourceVersion(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	created, err := pc.Create(ctx, "default", &types.Provider{Name: "openai", Type: "openai"})
	require.NoError(t, err)
	updated, err := pc.Update(ctx, "default", created)
	require.NoError(t, err)

	_, err = pc.Update(ctx, "default", created)
	assert.True(t, types.IsConflict(err), "got %v", err)

	got, err := pc.Get(ctx, "default", "openai")
	require.NoError(t, err)
	assert.Equal(t, updated, got)
}

func TestProvider_Update_ConcurrentSameVersionSucceedsOnce(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	provider, err := pc.Create(ctx, "default", &types.Provider{Name: "openai", Type: "openai"})
	require.NoError(t, err)
	for range 200 {
		assert.Equal(t, 1, countSuccesses(t, func() error {
			_, err := pc.Update(ctx, "default", provider)
			return err
		}))
		provider, err = pc.Get(ctx, "default", "openai")
		require.NoError(t, err)
	}
}

// countSuccesses calls update from several goroutines at once and returns how
// many calls succeeded. Every other call must fail with Conflict.
func countSuccesses(t *testing.T, update func() error) int {
	t.Helper()
	var succeeded atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := update(); err == nil {
				succeeded.Add(1)
			} else {
				assert.True(t, types.IsConflict(err), "got %v", err)
			}
		}()
	}
	wg.Wait()
	return int(succeeded.Load())
}

func TestProvider_Update_NotFound(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	_, err := pc.Update(ctx, "default", &types.Provider{Name: "nonexistent"})
	require.Error(t, err)
	assert.True(t, types.IsNotFound(err))
}

func TestProvider_Delete(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	_, _ = pc.Create(ctx, "default", &types.Provider{Name: "openai"})

	_, err := pc.Delete(ctx, "default", "openai")
	require.NoError(t, err)

	_, err = pc.Get(ctx, "default", "openai")
	require.Error(t, err)
	assert.True(t, types.IsNotFound(err))
}

func TestProvider_Delete_Idempotent(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	_, err := pc.Delete(ctx, "default", "nonexistent", types.DeleteOptions{AllowMissing: true})
	require.NoError(t, err)
}

func TestProvider_Ensure_CreatesIfMissing(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	p := &types.Provider{
		Name: "openai",
		Type: "openai",
		Spec: types.ProviderSpec{Config: map[string]string{"model": "gpt-4"}},
	}

	result, err := pc.Ensure(ctx, "default", p)
	require.NoError(t, err)
	assert.Equal(t, "openai", result.Name)
	assert.Equal(t, "gpt-4", result.Spec.Config["model"])

	// Verify it was stored
	got, err := pc.Get(ctx, "default", "openai")
	require.NoError(t, err)
	assert.Equal(t, "gpt-4", got.Spec.Config["model"])
}

func TestProvider_Ensure_UpdatesIfExists(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	_, _ = pc.Create(ctx, "default", &types.Provider{
		Name: "openai",
		Type: "openai",
		Spec: types.ProviderSpec{Config: map[string]string{"model": "gpt-3.5"}},
	})

	result, err := pc.Ensure(ctx, "default", &types.Provider{
		Name: "openai",
		Type: "openai",
		Spec: types.ProviderSpec{Config: map[string]string{"model": "gpt-4"}},
	})
	require.NoError(t, err)
	assert.Equal(t, "gpt-4", result.Spec.Config["model"])
}

func TestProvider_DeepCopy_OnCreate(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	spec := types.ProviderSpec{
		Credentials:         map[string]string{"key": "secret"},
		Config:              map[string]string{"model": "gpt-4"},
		CredentialExpiresAt: map[string]time.Time{"key": time.Now()},
	}
	p := &types.Provider{
		Name:   "openai",
		Labels: map[string]string{"env": "test"},
		Spec:   spec,
	}

	result, err := pc.Create(ctx, "default", p)
	require.NoError(t, err)

	// Mutate inputs
	p.Labels["env"] = "mutated"
	p.Spec.Credentials["key"] = "mutated"
	p.Spec.Config["model"] = "mutated"

	got, err := pc.Get(ctx, "default", "openai")
	require.NoError(t, err)
	assert.Equal(t, "test", got.Labels["env"])
	assert.Equal(t, "secret", got.Spec.Credentials["key"])
	assert.Equal(t, "gpt-4", got.Spec.Config["model"])

	// Mutate returned object
	result.Labels["env"] = "mutated-return"
	got2, err := pc.Get(ctx, "default", "openai")
	require.NoError(t, err)
	assert.Equal(t, "test", got2.Labels["env"])
}

func TestProvider_DeepCopy_OnGet(t *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	_, _ = pc.Create(ctx, "default", &types.Provider{
		Name: "openai",
		Spec: types.ProviderSpec{Config: map[string]string{"model": "gpt-4"}},
	})

	got, err := pc.Get(ctx, "default", "openai")
	require.NoError(t, err)

	got.Spec.Config["model"] = "mutated"

	got2, err := pc.Get(ctx, "default", "openai")
	require.NoError(t, err)
	assert.Equal(t, "gpt-4", got2.Spec.Config["model"])
}

// --- T020: Concurrent provider access tests ---

func TestProvider_ConcurrentCreateGetListDeleteEnsure(_ *testing.T) {
	pc := newTestProviderClient()
	ctx := context.Background()

	const goroutines = 10
	const opsPerGoroutine = 20

	var wg sync.WaitGroup
	for i := 0; i < goroutines; i++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := 0; j < opsPerGoroutine; j++ {
				name := fmt.Sprintf("prov-%d-%d", id, j)
				p := &types.Provider{Name: name, Type: "test"}
				_, _ = pc.Create(ctx, "default", p)
				_, _ = pc.Get(ctx, "default", name)
				_, _ = pc.ListAll(ctx, "default")
				_, _ = pc.Update(ctx, "default", &types.Provider{Name: name, Type: "updated"})
				_, _ = pc.Ensure(ctx, "default", &types.Provider{Name: name, Type: "ensured"})
				_, _ = pc.Delete(ctx, "default", name)
			}
		}(i)
	}
	wg.Wait()
}
