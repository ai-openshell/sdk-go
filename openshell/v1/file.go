// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"
	"errors"
	"io"
)

// ErrTransportNotAvailable indicates that this SDK build has no file-transfer
// transport. Callers can detect it with errors.Is.
var ErrTransportNotAvailable = errors.New("openshell: file transport not available")

// FileInterface defines file transfer operations on sandboxes.
// Methods accept a sandbox name and resolve it to an ID internally.
type FileInterface interface {
	Upload(ctx context.Context, workspace, sandboxName string, localPath string, remotePath string) error
	// UploadArchive extracts an uncompressed tar archive into remoteDirectory
	// in the sandbox. Parent directories are created as needed. Callers are
	// responsible for including only safe relative entry paths.
	UploadArchive(ctx context.Context, workspace, sandboxName string, remoteDirectory string, archive io.Reader) error
	// Download copies a sandbox file or directory to localPath. A directory is
	// extracted directly into localPath; any symlink, hard link or special
	// entry fails the download, leaving earlier entries in place.
	Download(ctx context.Context, workspace, sandboxName string, remotePath string, localPath string) error
}
