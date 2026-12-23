// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

//go:build e2e

package e2e

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	v1 "github.com/ai-openshell/sdk-go/openshell/v1"
)

// createFileSandbox creates a ready sandbox for a Files test and deletes it
// when the test ends.
func createFileSandbox(ctx context.Context, t *testing.T) (*v1.Client, string) {
	t.Helper()
	client := clientOrSkip(t)

	name := uniqueName("files")
	_, err := client.Sandboxes().Create(ctx, "default", name, &v1.SandboxSpec{
		Policy:  defaultPolicy(),
		Command: []string{"sleep", "infinity"},
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cleanupCancel()
		_, err := client.Sandboxes().Delete(cleanupCtx, "default", name)
		require.NoError(t, err)
	})
	_, err = client.Sandboxes().WaitReady(ctx, "default", name)
	require.NoError(t, err)
	return client, name
}

// execSandbox runs a command in the sandbox and requires it to succeed. It
// returns stdout for callers that check content or hashes.
func execSandbox(ctx context.Context, t *testing.T, client *v1.Client, sandboxName, command string) string {
	t.Helper()
	result, err := client.Exec().Run(ctx, "default", sandboxName, []string{"sh", "-c", command}, v1.ExecOptions{})
	require.NoError(t, err)
	require.Equal(t, 0, result.ExitCode, "stdout: %s\nstderr: %s", result.Stdout, result.Stderr)
	return string(result.Stdout)
}

func sha256Hex(data []byte) string {
	return fmt.Sprintf("%x", sha256.Sum256(data))
}

func TestFilesUploadAndDownload(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	client, name := createFileSandbox(ctx, t)
	localDir := t.TempDir()

	// A few MiB crosses the upload credit window several times.
	payload := make([]byte, 3<<20)
	_, err := rand.Read(payload)
	require.NoError(t, err)
	localPath := filepath.Join(localDir, "payload.bin")
	require.NoError(t, os.WriteFile(localPath, payload, 0o644))
	wantHash := sha256Hex(payload)

	// A missing destination path is created, including its parent directory.
	remotePath := "/sandbox/uploads/nested/payload.bin"
	require.NoError(t, client.Files().Upload(ctx, "default", name, localPath, remotePath))
	require.Equal(t, fmt.Sprintf("%s  %s\n", wantHash, remotePath),
		execSandbox(ctx, t, client, name, "sha256sum "+remotePath))

	// A file download writes the exact local path and preserves the bytes.
	downloadedPath := filepath.Join(localDir, "downloaded.bin")
	require.NoError(t, client.Files().Download(ctx, "default", name, remotePath, downloadedPath))
	downloaded, err := os.ReadFile(downloadedPath)
	require.NoError(t, err)
	require.Equal(t, payload, downloaded)

	// A relative source resolves from the sandbox workspace.
	relativePath := filepath.Join(localDir, "relative.bin")
	require.NoError(t, client.Files().Download(ctx, "default", name, "uploads/nested/payload.bin", relativePath))
	relative, err := os.ReadFile(relativePath)
	require.NoError(t, err)
	require.Equal(t, payload, relative)

	// An existing directory destination receives the source basename.
	downloadDir := filepath.Join(localDir, "collection")
	require.NoError(t, os.Mkdir(downloadDir, 0o755))
	require.NoError(t, client.Files().Download(ctx, "default", name, remotePath, downloadDir))
	require.FileExists(t, filepath.Join(downloadDir, "payload.bin"))

	// A top-level destination is the CLI's directory heuristic: the file keeps
	// its local basename and lands at /sandbox/payload.bin.
	require.NoError(t, client.Files().Upload(ctx, "default", name, localPath, "/sandbox"))
	require.Equal(t, fmt.Sprintf("%s  /sandbox/payload.bin\n", wantHash),
		execSandbox(ctx, t, client, name, "sha256sum /sandbox/payload.bin"))

	// A trailing slash is a directory, and an existing file is overwritten.
	require.NoError(t, client.Files().Upload(ctx, "default", name, localPath, "/sandbox/uploads/nested/"))
	require.Equal(t, fmt.Sprintf("%s  /sandbox/uploads/nested/payload.bin\n", wantHash),
		execSandbox(ctx, t, client, name, "sha256sum /sandbox/uploads/nested/payload.bin"))

	// Directory contents are extracted under the local destination.
	execSandbox(ctx, t, client, name, "mkdir -p /sandbox/tree/sub && printf inner > /sandbox/tree/sub/inner.txt")
	treeDir := filepath.Join(localDir, "tree")
	require.NoError(t, client.Files().Download(ctx, "default", name, "/sandbox/tree", treeDir))
	inner, err := os.ReadFile(filepath.Join(treeDir, "sub", "inner.txt"))
	require.NoError(t, err)
	require.Equal(t, "inner", string(inner))
}

func TestFilesUploadArchive(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	client, name := createFileSandbox(ctx, t)

	var buf bytes.Buffer
	writer := tar.NewWriter(&buf)
	entries := []struct {
		name string
		mode int64
		body []byte
	}{
		{".claude/skills/demo/SKILL.md", 0o644, []byte("# Demo\n")},
		{".claude/plugins/demo/run.sh", 0o755, []byte("#!/bin/sh\n")},
	}
	for _, entry := range entries {
		require.NoError(t, writer.WriteHeader(&tar.Header{
			Name: entry.name, Mode: entry.mode, Size: int64(len(entry.body)), Typeflag: tar.TypeReg,
		}))
		_, err := writer.Write(entry.body)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())

	require.NoError(t, client.Files().UploadArchive(ctx, "default", name, "/sandbox/work/archive", &buf))
	for _, entry := range entries {
		remote := "/sandbox/work/archive/" + entry.name
		require.Equal(t, fmt.Sprintf("%s  %s\n", sha256Hex(entry.body), remote),
			execSandbox(ctx, t, client, name, "sha256sum "+remote))
	}
}

func TestFilesDownloadRefusesWorkspaceEscape(t *testing.T) {
	t.Parallel()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	client, name := createFileSandbox(ctx, t)
	localDir := t.TempDir()

	err := client.Files().Download(ctx, "default", name, "/etc/passwd", filepath.Join(localDir, "passwd"))
	require.ErrorContains(t, err, "outside the sandbox workspace")

	execSandbox(ctx, t, client, name, "ln -s /etc /sandbox/etc-link")
	err = client.Files().Download(ctx, "default", name, "/sandbox/etc-link/passwd", filepath.Join(localDir, "escaped"))
	require.ErrorContains(t, err, "outside the sandbox workspace")
	require.NoFileExists(t, filepath.Join(localDir, "escaped"))
}
