// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package converter

import (
	"testing"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSandboxUpdateToProtoCopiesInputs(t *testing.T) {
	image := ""
	update := types.SandboxUpdate{
		Image:       &image,
		Command:     []string{"/bin/worker"},
		Environment: map[string]string{"LOG_LEVEL": "debug"},
		Labels:      map[string]string{"tier": "worker"},
		Annotations: map[string]string{"owner": "team-a"},
	}
	req := SandboxUpdateToProto(update)
	image = "new-image"
	update.Command[0] = "new-command"
	update.Environment["LOG_LEVEL"] = "info"
	update.Labels["tier"] = "new-tier"
	update.Annotations["owner"] = "new-owner"

	require.NotNil(t, req.Image, "an explicitly empty image must reach server validation")
	assert.Empty(t, *req.Image)
	assert.Equal(t, []string{"/bin/worker"}, req.GetCommand().GetArgv())
	assert.Equal(t, map[string]string{"LOG_LEVEL": "debug"}, req.GetEnvironment().GetValues())
	assert.Equal(t, map[string]string{"tier": "worker"}, req.GetLabels().GetValues())
	assert.Equal(t, map[string]string{"owner": "team-a"}, req.GetAnnotations().GetValues())
}
