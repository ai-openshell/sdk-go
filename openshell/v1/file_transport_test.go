// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEncodeUploadPlan(t *testing.T) {
	line, err := encodeUploadPlan(uploadDestination{
		directory: "/sandbox/work",
		tarName:   "skill.md",
		expected:  &uploadExpectedDestination{Path: "/sandbox/work/skill.md", Kind: uploadKindMissing},
	})
	require.NoError(t, err)
	assert.Equal(t,
		`{"destination_directory":"/sandbox/work","expected_destination":{"path":"/sandbox/work/skill.md","kind":"missing"}}`+"\n",
		string(line))

	line, err = encodeUploadPlan(uploadDestination{directory: "/sandbox/", tarName: "skill.md"})
	require.NoError(t, err)
	assert.Equal(t,
		`{"destination_directory":"/sandbox/","expected_destination":null}`+"\n",
		string(line))
}

func TestResolveUploadDestination(t *testing.T) {
	tests := []struct {
		name       string
		remotePath string
		sourceName string
		probe      func(string) (string, error)
		want       uploadDestination
		wantProbe  bool
	}{
		{
			name:       "trailing slash is a directory without probing",
			remotePath: "/sandbox/work/",
			sourceName: "skill.md",
			want:       uploadDestination{directory: "/sandbox/work/", tarName: "skill.md"},
		},
		{
			name:       "top-level path is a directory without probing",
			remotePath: "/sandbox",
			sourceName: "skill.md",
			want:       uploadDestination{directory: "/sandbox", tarName: "skill.md"},
		},
		{
			name:       "existing directory receives the source basename",
			remotePath: "/sandbox/work/skills",
			sourceName: "skill.md",
			probe:      func(string) (string, error) { return uploadKindDirectory, nil },
			want: uploadDestination{
				directory: "/sandbox/work/skills",
				tarName:   "skill.md",
				expected:  &uploadExpectedDestination{Path: "/sandbox/work/skills", Kind: uploadKindDirectory},
			},
			wantProbe: true,
		},
		{
			name:       "existing file is replaced by basename",
			remotePath: "/sandbox/work/notes.txt",
			sourceName: "skill.md",
			probe:      func(string) (string, error) { return uploadKindFile, nil },
			want: uploadDestination{
				directory: "/sandbox/work",
				tarName:   "notes.txt",
				expected:  &uploadExpectedDestination{Path: "/sandbox/work/notes.txt", Kind: uploadKindFile},
			},
			wantProbe: true,
		},
		{
			name:       "missing relative destination is the exact filename",
			remotePath: "notes.txt",
			sourceName: "skill.md",
			probe:      func(string) (string, error) { return uploadKindMissing, nil },
			want: uploadDestination{
				directory: ".",
				tarName:   "notes.txt",
				expected:  &uploadExpectedDestination{Path: "notes.txt", Kind: uploadKindMissing},
			},
			wantProbe: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			probed := false
			probe := tt.probe
			if probe == nil {
				probe = func(string) (string, error) {
					t.Fatal("probe must not be called")
					return "", nil
				}
			} else {
				inner := probe
				probe = func(path string) (string, error) {
					probed = true
					return inner(path)
				}
			}
			got, err := resolveUploadDestinationWithProbe(tt.remotePath, tt.sourceName, probe)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantProbe, probed)
		})
	}
}

func TestResolveUploadDestinationRejectsEmptyPath(t *testing.T) {
	_, err := resolveUploadDestinationWithProbe("", "skill.md", func(string) (string, error) {
		t.Fatal("probe must not be called")
		return "", nil
	})
	require.Error(t, err)
}

func TestSplitSandboxPath(t *testing.T) {
	tests := []struct {
		path string
		dir  string
		base string
	}{
		{"/sandbox/work/notes.txt", "/sandbox/work", "notes.txt"},
		{"/sandbox", "/", "sandbox"},
		{"notes.txt", ".", "notes.txt"},
		{"/", "/", ""},
	}
	for _, tt := range tests {
		dir, base := splitSandboxPath(tt.path)
		assert.Equal(t, tt.dir, dir, tt.path)
		assert.Equal(t, tt.base, base, tt.path)
	}
}

func TestShellEscape(t *testing.T) {
	assert.Equal(t, `'plain'`, shellEscape("plain"))
	assert.Equal(t, `'it'\''s'`, shellEscape("it's"))
}

func TestWriteUploadTarSingleFile(t *testing.T) {
	dir := t.TempDir()
	local := filepath.Join(dir, "skill.md")
	require.NoError(t, os.WriteFile(local, []byte("# Skill\n"), 0o644))
	info, err := os.Stat(local)
	require.NoError(t, err)

	var buf bytes.Buffer
	require.NoError(t, writeUploadTar(&buf, local, "skill.md", info))

	tr := tar.NewReader(&buf)
	header, err := tr.Next()
	require.NoError(t, err)
	assert.Equal(t, "skill.md", header.Name)
	assert.Equal(t, int64(len("# Skill\n")), header.Size)

	content, err := io.ReadAll(tr)
	require.NoError(t, err)
	assert.Equal(t, "# Skill\n", string(content))
}
