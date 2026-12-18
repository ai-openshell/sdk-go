// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
)

// The supervisor's upload subsystem. The client sends one JSON plan line, the
// raw tar archive, then EOF. The supervisor returns big-endian uint64 totals
// of archive bytes accepted by extraction; the first total, zero, means
// extraction started. Extraction output is stderr, and the SSH exit status is
// the result. The constants mirror openshell-core's upload module.
const (
	uploadSubsystem        = "openshell-upload-v1"
	uploadWindowBytes      = 1 << 20
	uploadAckIntervalBytes = 256 << 10
	uploadChunkBytes       = 64 << 10
	uploadPlanMaxBytes     = 16 << 10
	uploadStderrMaxBytes   = 16 << 10
	uploadHandshakeTimeout = 30 * time.Second
)

// A chunk must fit in the window even when no new credit has arrived, so a
// drained extractor always returns enough credit for the next chunk.
const _ = uploadChunkBytes <= uploadWindowBytes-uploadAckIntervalBytes

// defaultSSHTransport carries files over the gateway's sandbox SSH relay.
// Upload uses the supervisor's openshell-upload-v1 subsystem; download streams
// a tar archive over a plain SSH exec session.
type defaultSSHTransport struct{}

func (*defaultSSHTransport) available() bool { return true }

func (*defaultSSHTransport) upload(
	ctx context.Context,
	session *pb.CreateSshSessionResponse,
	sshIface SSHInterface,
	workspace, sandboxName, localPath, remotePath string,
) error {
	info, err := os.Stat(localPath)
	if err != nil {
		return fmt.Errorf("local file error: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("local path is not a regular file: %s", localPath)
	}

	client, cleanup, err := connectSandboxSSH(ctx, sshIface, workspace, sandboxName, session, "upload")
	if err != nil {
		return err
	}
	defer cleanup()

	dest, err := resolveUploadDestination(ctx, client, remotePath, filepath.Base(localPath))
	if err != nil {
		return err
	}
	archive, waitTar := streamUploadTar(localPath, dest.tarName, info)
	uploadErr := uploadArchiveToClient(ctx, client, dest, archive)
	tarErr := waitTar()
	if uploadErr != nil {
		return uploadErr
	}
	if tarErr != nil {
		return fmt.Errorf("upload: build archive: %w", tarErr)
	}
	return nil
}

// uploadArchive extracts archive into remoteDirectory in the sandbox.
func (*defaultSSHTransport) uploadArchive(
	ctx context.Context,
	session *pb.CreateSshSessionResponse,
	sshIface SSHInterface,
	workspace, sandboxName, remoteDirectory string,
	archive io.Reader,
) error {
	client, cleanup, err := connectSandboxSSH(ctx, sshIface, workspace, sandboxName, session, "upload")
	if err != nil {
		return err
	}
	defer cleanup()
	return uploadArchiveToClient(ctx, client, uploadDestination{directory: remoteDirectory}, archive)
}

// uploadArchiveToClient streams archive through the supervisor's upload
// subsystem into dest.directory. dest.expected is nil for archive uploads, so
// no destination probe runs.
func uploadArchiveToClient(ctx context.Context, client *ssh.Client, dest uploadDestination, archive io.Reader) error {
	plan, err := encodeUploadPlan(dest)
	if err != nil {
		return err
	}
	upload, err := openUploadSubsystem(client)
	if err != nil {
		return err
	}
	defer func() { _ = upload.channel.Close() }()

	stderrDone := make(chan string, 1)
	go func() { stderrDone <- readLimitedString(upload.channel.Stderr(), uploadStderrMaxBytes) }()
	acks := newUploadAcks(upload.channel)

	if _, err := upload.channel.Write(plan); err != nil {
		return fmt.Errorf("upload: write plan: %w", err)
	}
	if err := acks.waitStarted(ctx); err != nil {
		return fmt.Errorf("upload: wait for extraction: %w", err)
	}

	sent, err := streamArchive(ctx, upload.channel, acks, archive)
	if err != nil {
		return err
	}
	if err := upload.channel.CloseWrite(); err != nil {
		return fmt.Errorf("upload: close archive stream: %w", err)
	}
	exitErr := upload.waitExit(ctx)
	diagnostic := <-stderrDone
	final, ackErr := acks.waitFinished(ctx)
	if exitErr != nil {
		return fmt.Errorf("sandbox upload failed: %w%s", exitErr, uploadDiagnostic(diagnostic))
	}
	if ackErr != nil {
		return fmt.Errorf("upload: %w%s", ackErr, uploadDiagnostic(diagnostic))
	}
	if final != sent {
		return fmt.Errorf("sandbox acknowledged %d of %d upload bytes%s", final, sent, uploadDiagnostic(diagnostic))
	}
	return nil
}

const (
	sandboxSourceFile      = "file"
	sandboxSourceDirectory = "dir"
)

// resolveSandboxSourcePath discovers the sandbox workspace root in one probe
// and resolves every symlink in sourcePath. A path that resolves outside the
// workspace is refused before any archive command runs.
func resolveSandboxSourcePath(ctx context.Context, client *ssh.Client, sourcePath string) (string, error) {
	operand := sourcePath
	if !path.IsAbs(operand) {
		operand = "./" + operand
	}
	command := "pwd -P && if [ -e " + shellEscape(operand) + " ]; then realpath " + shellEscape(operand) + "; fi"
	out, err := runSSHCommand(ctx, client, command)
	if err != nil {
		return "", fmt.Errorf("download: resolve sandbox path %q: %w", sourcePath, err)
	}
	lines := strings.Split(out, "\n")
	if len(lines) > 2 {
		return "", fmt.Errorf("download: unexpected response resolving sandbox path %q", sourcePath)
	}
	root := strings.TrimSuffix(lines[0], "\r")
	if err := validateSandboxWorkspaceRoot(root); err != nil {
		return "", err
	}
	resolved := ""
	if len(lines) > 1 {
		resolved = strings.TrimSuffix(lines[1], "\r")
	}
	if resolved == "" {
		return "", fmt.Errorf("download: sandbox source path %q does not exist", sourcePath)
	}
	if !pathIsOrUnder(resolved, root) {
		return "", fmt.Errorf("download: sandbox source path %q resolves to %q, outside the sandbox workspace %q", sourcePath, resolved, root)
	}
	return resolved, nil
}

func validateSandboxWorkspaceRoot(root string) error {
	switch {
	case root == "":
		return errors.New("download: sandbox workspace root is empty")
	case !path.IsAbs(root):
		return fmt.Errorf("download: sandbox workspace root %q is not absolute", root)
	case path.Clean(root) != root:
		return fmt.Errorf("download: sandbox workspace root %q is not canonical", root)
	case root == "/":
		return errors.New("download: sandbox workspace resolved to the container root")
	default:
		return nil
	}
}

func pathIsOrUnder(p, root string) bool {
	p, root = path.Clean(p), path.Clean(root)
	return p == root || strings.HasPrefix(p, root+"/")
}

func runSSHCommand(ctx context.Context, client *ssh.Client, command string) (string, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", err
	}
	defer func() { _ = sess.Close() }()
	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()

	out, err := sess.Output(command)
	if err != nil {
		return "", err
	}
	return strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r"), nil
}

func probeSandboxSourceKind(ctx context.Context, client *ssh.Client, resolved string) (string, error) {
	command := "if [ -d " + shellEscape(resolved) +
		" ]; then printf dir; elif [ -e " + shellEscape(resolved) +
		" ]; then printf file; else printf missing; fi"
	kind, err := runSSHCommand(ctx, client, command)
	if err != nil {
		return "", fmt.Errorf("download: probe source %q: %w", resolved, err)
	}
	switch kind {
	case sandboxSourceFile, sandboxSourceDirectory:
		return kind, nil
	case "missing":
		return "", fmt.Errorf("download: sandbox source path %q does not exist", resolved)
	default:
		return "", fmt.Errorf("download: unexpected source probe result %q", kind)
	}
}

func downloadSandboxFile(ctx context.Context, client *ssh.Client, resolved, localPath string) error {
	parent, basename := splitSandboxPath(resolved)
	if basename == "" {
		return fmt.Errorf("download: source path %q has no basename", resolved)
	}
	finalPath, err := resolveLocalDownloadTarget(localPath, basename)
	if err != nil {
		return err
	}
	stagingParent := filepath.Dir(finalPath)
	if err := os.MkdirAll(stagingParent, 0o755); err != nil {
		return fmt.Errorf("download: create local destination directory %q: %w", stagingParent, err)
	}
	staging, err := os.MkdirTemp(stagingParent, ".openshell-download-*")
	if err != nil {
		return fmt.Errorf("download: create staging directory: %w", err)
	}
	defer func() { _ = os.RemoveAll(staging) }()

	command := "tar cf - -C " + shellEscape(parent) + " -- " + shellEscape(basename)
	if err := streamSandboxTar(ctx, client, command, staging); err != nil {
		return err
	}
	staged := filepath.Join(staging, basename)
	info, err := os.Lstat(staged)
	if err != nil {
		return fmt.Errorf("download: archive did not contain %q: %w", basename, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("download: archived entry %q is not a regular file", basename)
	}
	if existing, err := os.Lstat(finalPath); err == nil && existing.IsDir() {
		return fmt.Errorf("download: cannot overwrite directory %q with a file", finalPath)
	}
	if err := os.MkdirAll(filepath.Dir(finalPath), 0o755); err != nil {
		return fmt.Errorf("download: create local destination directory: %w", err)
	}
	if err := os.Rename(staged, finalPath); err != nil {
		return fmt.Errorf("download: place file at %q: %w", finalPath, err)
	}
	return nil
}

func resolveLocalDownloadTarget(localPath, basename string) (string, error) {
	if localPath == "" {
		return "", errors.New("download: local path must not be empty")
	}
	if basename == "" {
		return "", errors.New("download: source basename is empty")
	}
	info, err := os.Lstat(localPath)
	trailingSeparator := strings.HasSuffix(localPath, "/") || strings.HasSuffix(localPath, string(os.PathSeparator))
	if trailingSeparator || (err == nil && info.IsDir()) {
		return filepath.Join(localPath, basename), nil
	}
	return localPath, nil
}

func downloadSandboxDirectory(ctx context.Context, client *ssh.Client, resolved, localPath string) error {
	if localPath == "" {
		return errors.New("download: local path must not be empty")
	}
	if info, err := os.Lstat(localPath); err == nil && !info.IsDir() {
		return fmt.Errorf("download: cannot extract directory over non-directory %q", localPath)
	}
	if err := os.MkdirAll(localPath, 0o755); err != nil {
		return fmt.Errorf("download: create local destination directory %q: %w", localPath, err)
	}
	command := "tar cf - -C " + shellEscape(resolved) + " ."
	return streamSandboxTar(ctx, client, command, localPath)
}

func streamSandboxTar(ctx context.Context, client *ssh.Client, command, dest string) error {
	sess, err := client.NewSession()
	if err != nil {
		return fmt.Errorf("download: open SSH session: %w", err)
	}
	defer func() { _ = sess.Close() }()

	stdout, err := sess.StdoutPipe()
	if err != nil {
		return fmt.Errorf("download: open tar stdout: %w", err)
	}
	stderr, err := sess.StderrPipe()
	if err != nil {
		return fmt.Errorf("download: open tar stderr: %w", err)
	}
	stderrDone := make(chan string, 1)
	go func() { stderrDone <- readLimitedString(stderr, uploadStderrMaxBytes) }()

	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()

	if err := sess.Start(command); err != nil {
		return fmt.Errorf("download: start tar: %w", err)
	}
	extractErr := extractSandboxTar(ctx, stdout, dest)
	if extractErr != nil {
		_ = sess.Close()
		diagnostic := <-stderrDone
		return fmt.Errorf("download: extract archive: %w%s", extractErr, uploadDiagnostic(diagnostic))
	}
	waitErr := sess.Wait()
	diagnostic := <-stderrDone
	if waitErr != nil {
		return fmt.Errorf("sandbox download failed: %w%s", waitErr, uploadDiagnostic(diagnostic))
	}
	return nil
}

func extractSandboxTar(ctx context.Context, r io.Reader, dest string) error {
	archive := tar.NewReader(r)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := archive.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		target, err := safeTarTarget(dest, header.Name)
		if err != nil {
			return err
		}
		mode := os.FileMode(header.Mode) & os.ModePerm
		switch header.Typeflag {
		case tar.TypeDir:
			if mode == 0 {
				mode = 0o755
			}
			if err := os.MkdirAll(target, mode); err != nil {
				return err
			}
		case tar.TypeReg:
			if mode == 0 {
				mode = 0o644
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			file, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			_, copyErr := io.CopyN(file, archive, header.Size)
			closeErr := file.Close()
			if copyErr != nil {
				return copyErr
			}
			if closeErr != nil {
				return closeErr
			}
		default:
			return fmt.Errorf("download: unsupported archive entry type %d for %q", header.Typeflag, header.Name)
		}
	}
}

func safeTarTarget(dest, name string) (string, error) {
	cleaned := path.Clean(strings.TrimPrefix(name, "./"))
	if cleaned == "." {
		return dest, nil
	}
	if path.IsAbs(cleaned) || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("download: archive entry escapes destination: %q", name)
	}
	target := filepath.Join(dest, filepath.FromSlash(cleaned))
	rel, err := filepath.Rel(dest, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("download: archive entry escapes destination: %q", name)
	}
	return target, nil
}

// uploadChannel is the raw SSH session channel carrying the upload subsystem.
// A session-level *ssh.Session cannot be waited on after RequestSubsystem, so
// the channel is opened directly to read the supervisor's exit status.
type uploadChannel struct {
	channel  ssh.Channel
	requests <-chan *ssh.Request
}

func openUploadSubsystem(client *ssh.Client) (*uploadChannel, error) {
	channel, requests, err := client.OpenChannel("session", nil)
	if err != nil {
		return nil, fmt.Errorf("upload: open SSH session: %w", err)
	}
	ok, err := channel.SendRequest("subsystem", true, ssh.Marshal(struct{ Subsystem string }{uploadSubsystem}))
	if err != nil {
		_ = channel.Close()
		return nil, fmt.Errorf("upload: request %s subsystem: %w", uploadSubsystem, err)
	}
	if !ok {
		_ = channel.Close()
		return nil, fmt.Errorf("upload: sandbox rejected the %s subsystem (upgrade the sandbox supervisor)", uploadSubsystem)
	}
	return &uploadChannel{channel: channel, requests: requests}, nil
}

func (u *uploadChannel) waitExit(ctx context.Context) error {
	var status uint32
	var exitSignal string
	var haveStatus bool
	for {
		select {
		case request, ok := <-u.requests:
			if !ok {
				switch {
				case exitSignal != "":
					return fmt.Errorf("terminated by signal %s", exitSignal)
				case !haveStatus:
					return errors.New("sandbox closed the upload channel without an exit status")
				case status != 0:
					return fmt.Errorf("exit status %d", status)
				default:
					return nil
				}
			}
			switch request.Type {
			case "exit-status":
				var payload struct{ Status uint32 }
				_ = ssh.Unmarshal(request.Payload, &payload)
				status, haveStatus = payload.Status, true
			case "exit-signal":
				var payload struct {
					Signal       string
					CoreDumped   bool
					ErrorMessage string
					Lang         string
				}
				_ = ssh.Unmarshal(request.Payload, &payload)
				exitSignal = payload.Signal
			default:
				_ = request.Reply(false, nil)
			}
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (*defaultSSHTransport) download(
	ctx context.Context,
	session *pb.CreateSshSessionResponse,
	sshIface SSHInterface,
	workspace, sandboxName, remotePath, localPath string,
) error {
	client, cleanup, err := connectSandboxSSH(ctx, sshIface, workspace, sandboxName, session, "download")
	if err != nil {
		return err
	}
	defer cleanup()

	resolved, err := resolveSandboxSourcePath(ctx, client, remotePath)
	if err != nil {
		return err
	}
	kind, err := probeSandboxSourceKind(ctx, client, resolved)
	if err != nil {
		return err
	}
	switch kind {
	case sandboxSourceFile:
		return downloadSandboxFile(ctx, client, resolved, localPath)
	case sandboxSourceDirectory:
		return downloadSandboxDirectory(ctx, client, resolved, localPath)
	default:
		return fmt.Errorf("download: unexpected source kind %q", kind)
	}
}

// sessionTunnel opens the relay with an existing SSH session token.
type sessionTunnel interface {
	tunnelWithToken(ctx context.Context, workspace, sandboxName, token string, port uint32, opts ...TunnelOption) (io.ReadWriteCloser, error)
}

// openSandboxSSHRelay reuses the caller's SSH session when the interface
// supports it, as the CLI does; test and custom interfaces fall back to Tunnel.
func openSandboxSSHRelay(ctx context.Context, sshIface SSHInterface, workspace, sandboxName string, session *pb.CreateSshSessionResponse) (io.ReadWriteCloser, error) {
	if token := session.GetToken(); token != "" {
		if st, ok := sshIface.(sessionTunnel); ok {
			return st.tunnelWithToken(ctx, workspace, sandboxName, token, 22)
		}
	}
	return sshIface.Tunnel(ctx, workspace, sandboxName, 22)
}

func connectSandboxSSH(
	ctx context.Context,
	sshIface SSHInterface,
	workspace, sandboxName string,
	session *pb.CreateSshSessionResponse,
	operation string,
) (*ssh.Client, func(), error) {
	relay, err := openSandboxSSHRelay(ctx, sshIface, workspace, sandboxName, session)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: open sandbox SSH relay: %w", operation, err)
	}
	conn := newRelayConn(relay)
	stopCancel := context.AfterFunc(ctx, func() { _ = conn.Close() })
	handshakeTimer := time.AfterFunc(uploadHandshakeTimeout, func() { _ = conn.Close() })
	client, err := dialSandboxSSH(conn, session)
	handshakeTimer.Stop()
	if err != nil {
		stopCancel()
		_ = conn.Close()
		return nil, nil, fmt.Errorf("%s: %w", operation, err)
	}
	cleanup := func() {
		stopCancel()
		_ = client.Close()
	}
	return client, cleanup, nil
}

// relayConn adapts the gateway's raw SSH relay stream to net.Conn for the SSH
// handshake. Deadlines are no-ops; the caller's context closes the stream.
type relayConn struct {
	io.ReadWriteCloser
	closeOnce sync.Once
}

func newRelayConn(r io.ReadWriteCloser) *relayConn {
	return &relayConn{ReadWriteCloser: r}
}

func (c *relayConn) Close() error {
	var err error
	c.closeOnce.Do(func() { err = c.ReadWriteCloser.Close() })
	return err
}

func (c *relayConn) LocalAddr() net.Addr  { return relayAddr("local") }
func (c *relayConn) RemoteAddr() net.Addr { return relayAddr("sandbox") }

func (c *relayConn) SetDeadline(time.Time) error      { return nil }
func (c *relayConn) SetReadDeadline(time.Time) error  { return nil }
func (c *relayConn) SetWriteDeadline(time.Time) error { return nil }

type relayAddr string

func (a relayAddr) Network() string { return "openshell" }
func (a relayAddr) String() string  { return string(a) }

// dialSandboxSSH runs the SSH handshake over the gateway relay. The supervisor
// accepts the "none" method after the relay token authorized the tunnel; the
// host key is checked against the fingerprint the gateway returned.
func dialSandboxSSH(conn net.Conn, session *pb.CreateSshSessionResponse) (*ssh.Client, error) {
	fingerprint := session.GetHostKeyFingerprint()
	if fingerprint == "" {
		return nil, errors.New("the gateway returned no sandbox host key fingerprint; refusing an unverified SSH connection")
	}
	config := &ssh.ClientConfig{
		User: "sandbox",
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			if got := ssh.FingerprintSHA256(key); got != fingerprint {
				return fmt.Errorf("sandbox SSH host key %s does not match the gateway fingerprint %s", got, fingerprint)
			}
			return nil
		},
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, "sandbox:22", config)
	if err != nil {
		return nil, fmt.Errorf("SSH handshake with the sandbox: %w", err)
	}
	return ssh.NewClient(c, chans, reqs), nil
}

// uploadDestination is where the archive is extracted, the entry name inside
// it, and the destination type observed before extraction.
type uploadDestination struct {
	directory string
	tarName   string
	expected  *uploadExpectedDestination
}

type uploadPlan struct {
	DestinationDirectory string                     `json:"destination_directory"`
	ExpectedDestination  *uploadExpectedDestination `json:"expected_destination"`
}

type uploadExpectedDestination struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

const (
	uploadKindDirectory = "directory"
	uploadKindFile      = "file"
	uploadKindMissing   = "missing"
)

func resolveUploadDestination(ctx context.Context, client *ssh.Client, remotePath, sourceName string) (uploadDestination, error) {
	return resolveUploadDestinationWithProbe(remotePath, sourceName, func(path string) (string, error) {
		return probeUploadDestination(ctx, client, path)
	})
}

func resolveUploadDestinationWithProbe(remotePath, sourceName string, probe func(string) (string, error)) (uploadDestination, error) {
	if remotePath == "" {
		return uploadDestination{}, errors.New("upload: remote path must not be empty")
	}
	if strings.HasSuffix(remotePath, "/") {
		return uploadDestination{directory: remotePath, tarName: sourceName}, nil
	}
	dir, base := splitSandboxPath(remotePath)
	// A top-level path is an existing directory, matching the CLI's
	// /name heuristic. No probe is needed.
	if dir == "/" {
		return uploadDestination{directory: remotePath, tarName: sourceName}, nil
	}
	kind, err := probe(remotePath)
	if err != nil {
		return uploadDestination{}, err
	}
	if kind == uploadKindDirectory {
		return uploadDestination{
			directory: remotePath,
			tarName:   sourceName,
			expected:  &uploadExpectedDestination{Path: remotePath, Kind: kind},
		}, nil
	}
	return uploadDestination{
		directory: dir,
		tarName:   base,
		expected:  &uploadExpectedDestination{Path: remotePath, Kind: kind},
	}, nil
}

func probeUploadDestination(ctx context.Context, client *ssh.Client, remotePath string) (string, error) {
	sess, err := client.NewSession()
	if err != nil {
		return "", fmt.Errorf("upload: open destination probe session: %w", err)
	}
	defer func() { _ = sess.Close() }()

	stop := context.AfterFunc(ctx, func() { _ = sess.Close() })
	defer stop()

	out, err := sess.Output(buildUploadDestinationProbe(remotePath))
	if err != nil {
		return "", fmt.Errorf("upload: probe destination %q: %w", remotePath, err)
	}
	kind := string(out)
	switch kind {
	case uploadKindDirectory, uploadKindFile, uploadKindMissing:
		return kind, nil
	default:
		return "", fmt.Errorf("upload: unexpected destination probe result %q", kind)
	}
}

// buildUploadDestinationProbe mirrors openshell-core's probe. It checks every
// existing parent before treating a failed existence check as absence, and
// prints directory, file, or missing.
func buildUploadDestinationProbe(remotePath string) string {
	parent, _ := splitSandboxPath(remotePath)
	return uploadDestinationKindScript + "\nupload_destination_kind " + shellEscape(remotePath) + " " + shellEscape(parent)
}

const uploadDestinationKindScript = `upload_destination_kind() {
    upload_path=$1
    upload_parent=$2
    while :; do
        if [ -d "$upload_parent" ]; then
            if [ ! -x "$upload_parent" ]; then
                printf 'cannot inspect upload destination parent: %s\n' "$upload_parent" >&2
                return 1
            fi
        elif [ -e "$upload_parent" ] || [ -L "$upload_parent" ]; then
            printf 'upload destination parent is not a directory: %s\n' "$upload_parent" >&2
            return 1
        fi
        case "$upload_parent" in
            /|.) break ;;
            */*) upload_parent=${upload_parent%/*}; [ -n "$upload_parent" ] || upload_parent=/ ;;
            *) upload_parent=. ;;
        esac
    done
    if [ -d "$upload_path" ]; then
        printf directory
    elif [ -e "$upload_path" ] || [ -L "$upload_path" ]; then
        printf file
    else
        printf missing
    fi
}`

func splitSandboxPath(p string) (string, string) {
	i := strings.LastIndex(p, "/")
	switch {
	case i < 0:
		return ".", p
	case i == 0:
		return "/", p[1:]
	default:
		return p[:i], p[i+1:]
	}
}

func shellEscape(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func encodeUploadPlan(dest uploadDestination) ([]byte, error) {
	if dest.directory == "" || strings.ContainsRune(dest.directory, '\x00') {
		return nil, errors.New("upload: invalid destination directory")
	}
	if dest.expected != nil && (dest.expected.Path == "" || strings.ContainsRune(dest.expected.Path, '\x00')) {
		return nil, errors.New("upload: invalid expected destination")
	}
	line, err := json.Marshal(uploadPlan{
		DestinationDirectory: dest.directory,
		ExpectedDestination:  dest.expected,
	})
	if err != nil {
		return nil, fmt.Errorf("upload: encode plan: %w", err)
	}
	if len(line) > uploadPlanMaxBytes {
		return nil, errors.New("upload: plan exceeds the supervisor limit")
	}
	return append(line, '\n'), nil
}

// streamUploadTar starts a goroutine that builds a single-file tar archive
// into a pipe, so a large file never sits in memory. wait must be called after
// streaming; it closes the pipe (unblocking an abandoned writer) and returns
// the tar builder's error.
func streamUploadTar(localPath, name string, info os.FileInfo) (io.Reader, func() error) {
	pr, pw := io.Pipe()
	tarErr := make(chan error, 1)
	go func() {
		err := writeUploadTar(pw, localPath, name, info)
		_ = pw.CloseWithError(err)
		tarErr <- err
	}()
	return pr, func() error {
		_ = pr.Close()
		return <-tarErr
	}
}

// streamArchive copies archive to the upload subsystem while respecting the
// supervisor's credit window.
func streamArchive(ctx context.Context, w io.Writer, acks *uploadAcks, archive io.Reader) (int64, error) {
	var sent int64
	buf := make([]byte, uploadChunkBytes)
	for {
		n, readErr := archive.Read(buf)
		if n > 0 {
			if err := acks.waitWindow(ctx, sent, n); err != nil {
				return sent, fmt.Errorf("upload: wait for archive credit: %w", err)
			}
			if _, err := w.Write(buf[:n]); err != nil {
				return sent, fmt.Errorf("upload: write archive: %w", err)
			}
			sent += int64(n)
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return sent, fmt.Errorf("upload: read archive: %w", readErr)
		}
	}
	return sent, nil
}

func writeUploadTar(w io.Writer, localPath, name string, info os.FileInfo) error {
	if name == "" || name == "." || name == "/" || strings.ContainsAny(name, `/\`) {
		return fmt.Errorf("invalid archive entry name %q", name)
	}
	tw := tar.NewWriter(w)
	header, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	header.Name = name
	header.Typeflag = tar.TypeReg
	header.Format = tar.FormatPAX
	if err := tw.WriteHeader(header); err != nil {
		return err
	}
	f, err := os.Open(localPath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	if _, err := io.Copy(tw, f); err != nil {
		return err
	}
	return tw.Close()
}

// uploadAcks tracks the supervisor's extraction totals. The first total is
// zero and means extraction started; later totals grant more window.
type uploadAcks struct {
	mu      sync.Mutex
	acked   int64
	started bool
	done    bool
	err     error
	updated chan struct{}
}

func newUploadAcks(r io.Reader) *uploadAcks {
	a := &uploadAcks{updated: make(chan struct{}, 1)}
	go a.read(r)
	return a
}

func (a *uploadAcks) signal() {
	select {
	case a.updated <- struct{}{}:
	default:
	}
}

func (a *uploadAcks) read(r io.Reader) {
	var buf [8]byte
	for {
		_, err := io.ReadFull(r, buf[:])
		a.mu.Lock()
		switch {
		case err == nil:
			a.acked = int64(binary.BigEndian.Uint64(buf[:]))
			a.started = true
		case errors.Is(err, io.EOF) && a.started:
			a.done = true
		case errors.Is(err, io.EOF):
			a.err = errors.New("upload: supervisor closed the acknowledgement stream before extraction started")
			a.done = true
		default:
			a.err = fmt.Errorf("upload: read acknowledgement: %w", err)
			a.done = true
		}
		finished := a.done
		a.mu.Unlock()
		a.signal()
		if finished {
			return
		}
	}
}

func (a *uploadAcks) waitStarted(ctx context.Context) error {
	return a.wait(ctx, func() bool { return a.started })
}

func (a *uploadAcks) waitWindow(ctx context.Context, sent int64, n int) error {
	return a.wait(ctx, func() bool {
		return sent+int64(n)-a.acked <= uploadWindowBytes
	})
}

func (a *uploadAcks) wait(ctx context.Context, ready func() bool) error {
	for {
		a.mu.Lock()
		ok, err, done := ready(), a.err, a.done
		a.mu.Unlock()
		if ok {
			return nil
		}
		if err != nil {
			return err
		}
		if done {
			return io.ErrUnexpectedEOF
		}
		select {
		case <-a.updated:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (a *uploadAcks) waitFinished(ctx context.Context) (int64, error) {
	for {
		a.mu.Lock()
		if a.done {
			acked, err := a.acked, a.err
			a.mu.Unlock()
			return acked, err
		}
		a.mu.Unlock()
		select {
		case <-a.updated:
		case <-ctx.Done():
			return 0, ctx.Err()
		}
	}
}

type limitedBuffer struct {
	buf bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.buf.Len(); room > 0 {
		if len(p) > room {
			p = p[:room]
		}
		_, _ = b.buf.Write(p)
	}
	return len(p), nil
}

func readLimitedString(r io.Reader, limit int) string {
	var b limitedBuffer
	b.max = limit
	_, _ = io.Copy(&b, r)
	return strings.TrimSpace(b.buf.String())
}

func uploadDiagnostic(stderr string) string {
	if stderr == "" {
		return ""
	}
	return ": " + stderr
}
