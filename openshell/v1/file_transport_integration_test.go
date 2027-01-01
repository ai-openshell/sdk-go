// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"archive/tar"
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/ssh"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
)

// uploadTestServer is an in-process SSH server that accepts "none" auth and
// implements the supervisor side of openshell-upload-v1. It proves the relay
// handshake, host-key check, plan, tar stream, credit reads, and exit status.
type uploadTestServer struct {
	addr        string
	fingerprint string
	dest        string
	probeKind   string
	plans       chan uploadPlan
	execCommand func(command string, channel ssh.Channel) error
}

func startUploadTestServer(t *testing.T, dest, probeKind string) *uploadTestServer {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	require.NoError(t, err)
	signer, err := ssh.NewSignerFromKey(private)
	require.NoError(t, err)

	config := &ssh.ServerConfig{NoClientAuth: true}
	config.AddHostKey(signer)

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })

	s := &uploadTestServer{
		addr:        listener.Addr().String(),
		fingerprint: ssh.FingerprintSHA256(signer.PublicKey()),
		dest:        dest,
		probeKind:   probeKind,
		plans:       make(chan uploadPlan, 4),
	}
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		serverConn, chans, reqs, err := ssh.NewServerConn(conn, config)
		if err != nil {
			return
		}
		defer func() { _ = serverConn.Close() }()
		go ssh.DiscardRequests(reqs)
		for newChannel := range chans {
			if newChannel.ChannelType() != "session" {
				_ = newChannel.Reject(ssh.UnknownChannelType, "unknown channel type")
				continue
			}
			channel, channelReqs, err := newChannel.Accept()
			if err != nil {
				continue
			}
			go s.handleChannel(channel, channelReqs)
		}
	}()
	return s
}

func (s *uploadTestServer) handleChannel(channel ssh.Channel, requests <-chan *ssh.Request) {
	defer func() { _ = channel.Close() }()
	for request := range requests {
		switch request.Type {
		case "subsystem":
			var payload struct{ Subsystem string }
			_ = ssh.Unmarshal(request.Payload, &payload)
			if payload.Subsystem != uploadSubsystem {
				_ = request.Reply(false, nil)
				return
			}
			_ = request.Reply(true, nil)
			status := uint32(0)
			if err := s.serveUpload(channel); err != nil {
				status = 1
			}
			_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
			return
		case "exec":
			var payload struct{ Command string }
			_ = ssh.Unmarshal(request.Payload, &payload)
			_ = request.Reply(true, nil)
			status := uint32(0)
			var err error
			if s.execCommand != nil {
				err = s.execCommand(payload.Command, channel)
			} else {
				_, err = channel.Write([]byte(s.probeKind))
			}
			if err != nil {
				status = 1
			}
			_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
			return
		default:
			_ = request.Reply(false, nil)
		}
	}
}

func (s *uploadTestServer) serveUpload(channel ssh.Channel) error {
	reader := bufio.NewReader(channel)
	line, err := reader.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("read plan: %w", err)
	}
	var plan uploadPlan
	if err := json.Unmarshal(line, &plan); err != nil {
		return fmt.Errorf("decode plan: %w", err)
	}
	s.plans <- plan
	if err := writeUploadAck(channel, 0); err != nil {
		return err
	}

	counted := &countingReader{reader: reader}
	archive := tar.NewReader(counted)
	for {
		header, err := archive.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read archive: %w", err)
		}
		if header.Typeflag != tar.TypeReg {
			return fmt.Errorf("unexpected archive entry type %d", header.Typeflag)
		}
		target := filepath.Join(s.dest, header.Name)
		if !strings.HasPrefix(target, s.dest+string(os.PathSeparator)) {
			return fmt.Errorf("archive entry escapes destination: %q", header.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		file, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, os.FileMode(header.Mode))
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(file, archive)
		closeErr := file.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if _, err := io.Copy(io.Discard, counted); err != nil {
		return err
	}
	return writeUploadAck(channel, uint64(counted.n))
}

func writeUploadAck(w io.Writer, total uint64) error {
	return binary.Write(w, binary.BigEndian, total)
}

type countingReader struct {
	reader io.Reader
	n      int64
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.reader.Read(p)
	c.n += int64(n)
	return n, err
}

// uploadTunnel implements SSHInterface only for Tunnel: it dials the
// in-process SSH server instead of the gateway relay.
type uploadTunnel struct {
	addr   string
	tokens chan string
}

func (uploadTunnel) CreateSession(context.Context, string, string) (*types.SSHSession, error) {
	return &types.SSHSession{}, nil
}

func (uploadTunnel) RevokeSession(context.Context, string, string, ...DeleteOptions) (*types.DeletionResult, error) {
	return &types.DeletionResult{}, nil
}

func (t uploadTunnel) Tunnel(context.Context, string, string, uint32, ...TunnelOption) (io.ReadWriteCloser, error) {
	return net.Dial("tcp", t.addr)
}

func (t uploadTunnel) tunnelWithToken(_ context.Context, _, _, token string, _ uint32, _ ...TunnelOption) (io.ReadWriteCloser, error) {
	if t.tokens != nil {
		t.tokens <- token
	}
	return net.Dial("tcp", t.addr)
}

func TestUploadTransportSendsFile(t *testing.T) {
	dest := t.TempDir()
	server := startUploadTestServer(t, dest, uploadKindMissing)

	local := filepath.Join(t.TempDir(), "skill.md")
	require.NoError(t, os.WriteFile(local, []byte("# Skill\n"), 0o644))

	transport := &defaultSSHTransport{}
	err := transport.upload(
		context.Background(),
		&pb.CreateSshSessionResponse{HostKeyFingerprint: server.fingerprint},
		uploadTunnel{addr: server.addr},
		"default", "sandbox", local, "/sandbox/",
	)
	require.NoError(t, err)

	got, err := os.ReadFile(filepath.Join(dest, "skill.md"))
	require.NoError(t, err)
	assert.Equal(t, "# Skill\n", string(got))

	plan := <-server.plans
	assert.Equal(t, "/sandbox/", plan.DestinationDirectory)
	assert.Nil(t, plan.ExpectedDestination)
}

func TestUploadArchiveTransportReusesTheCallerSession(t *testing.T) {
	dest := t.TempDir()
	server := startUploadTestServer(t, dest, uploadKindMissing)
	tokens := make(chan string, 1)
	tunnel := uploadTunnel{addr: server.addr, tokens: tokens}

	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	require.NoError(t, writer.WriteHeader(&tar.Header{
		Name: "entry.txt", Mode: 0o644, Size: 5, Typeflag: tar.TypeReg,
	}))
	_, err := writer.Write([]byte("hello"))
	require.NoError(t, err)
	require.NoError(t, writer.Close())

	transport := &defaultSSHTransport{}
	err = transport.uploadArchive(
		context.Background(),
		&pb.CreateSshSessionResponse{HostKeyFingerprint: server.fingerprint, Token: "session-token"},
		tunnel, "default", "sandbox", "/sandbox/work", bytes.NewReader(archive.Bytes()),
	)
	require.NoError(t, err)
	assert.Equal(t, "session-token", <-tokens)
}

func TestUploadArchiveTransportSendsArchive(t *testing.T) {
	dest := t.TempDir()
	server := startUploadTestServer(t, dest, uploadKindMissing)

	var archive bytes.Buffer
	writer := tar.NewWriter(&archive)
	for _, entry := range []struct {
		name string
		mode int64
		body string
	}{
		{".claude/skills/a/SKILL.md", 0o644, "# Skill\n"},
		{".claude/plugins/p/run.sh", 0o755, "#!/bin/sh\n"},
	} {
		require.NoError(t, writer.WriteHeader(&tar.Header{
			Name: entry.name, Mode: entry.mode, Size: int64(len(entry.body)), Typeflag: tar.TypeReg,
		}))
		_, err := writer.Write([]byte(entry.body))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())

	transport := &defaultSSHTransport{}
	err := transport.uploadArchive(
		context.Background(),
		&pb.CreateSshSessionResponse{HostKeyFingerprint: server.fingerprint},
		uploadTunnel{addr: server.addr},
		"default", "sandbox", "/sandbox/work", bytes.NewReader(archive.Bytes()),
	)
	require.NoError(t, err)

	got, err := os.ReadFile(filepath.Join(dest, ".claude", "skills", "a", "SKILL.md"))
	require.NoError(t, err)
	assert.Equal(t, "# Skill\n", string(got))
	got, err = os.ReadFile(filepath.Join(dest, ".claude", "plugins", "p", "run.sh"))
	require.NoError(t, err)
	assert.Equal(t, "#!/bin/sh\n", string(got))

	plan := <-server.plans
	assert.Equal(t, "/sandbox/work", plan.DestinationDirectory)
	assert.Nil(t, plan.ExpectedDestination)
}

func TestUploadArchiveTransportRejectsHostKeyMismatch(t *testing.T) {
	server := startUploadTestServer(t, t.TempDir(), uploadKindMissing)

	transport := &defaultSSHTransport{}
	err := transport.uploadArchive(
		context.Background(),
		&pb.CreateSshSessionResponse{HostKeyFingerprint: "SHA256:wrong"},
		uploadTunnel{addr: server.addr},
		"default", "sandbox", "/sandbox/work", bytes.NewReader(nil),
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not match")
}

func TestUploadTransportProbesAndRenames(t *testing.T) {
	dest := t.TempDir()
	server := startUploadTestServer(t, dest, uploadKindFile)

	local := filepath.Join(t.TempDir(), "skill.md")
	require.NoError(t, os.WriteFile(local, []byte("renamed\n"), 0o644))

	transport := &defaultSSHTransport{}
	err := transport.upload(
		context.Background(),
		&pb.CreateSshSessionResponse{HostKeyFingerprint: server.fingerprint},
		uploadTunnel{addr: server.addr},
		"default", "sandbox", local, "/sandbox/work/notes.txt",
	)
	require.NoError(t, err)

	got, err := os.ReadFile(filepath.Join(dest, "notes.txt"))
	require.NoError(t, err)
	assert.Equal(t, "renamed\n", string(got))

	plan := <-server.plans
	assert.Equal(t, "/sandbox/work", plan.DestinationDirectory)
	require.NotNil(t, plan.ExpectedDestination)
	assert.Equal(t, "/sandbox/work/notes.txt", plan.ExpectedDestination.Path)
	assert.Equal(t, uploadKindFile, plan.ExpectedDestination.Kind)
}

func TestUploadTransportRejectsHostKeyMismatch(t *testing.T) {
	dest := t.TempDir()
	server := startUploadTestServer(t, dest, uploadKindMissing)

	local := filepath.Join(t.TempDir(), "skill.md")
	require.NoError(t, os.WriteFile(local, []byte("no\n"), 0o644))

	transport := &defaultSSHTransport{}
	err := transport.upload(
		context.Background(),
		&pb.CreateSshSessionResponse{HostKeyFingerprint: "SHA256:wrong"},
		uploadTunnel{addr: server.addr},
		"default", "sandbox", local, "/sandbox/",
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "does not match")
}

func TestDownloadTransportFile(t *testing.T) {
	root := "/sandbox"
	resolved := "/sandbox/work/notes.txt"
	archive := makeTestTar(t, []testTarEntry{
		{name: "notes.txt", mode: 0o644, typeflag: tar.TypeReg, content: "hello\n"},
	})
	server := startUploadTestServer(t, t.TempDir(), uploadKindMissing)
	server.execCommand = downloadExecHandler(root, resolved, sandboxSourceFile, archive)

	local := filepath.Join(t.TempDir(), "out.txt")
	transport := &defaultSSHTransport{}
	err := transport.download(
		context.Background(),
		&pb.CreateSshSessionResponse{HostKeyFingerprint: server.fingerprint},
		uploadTunnel{addr: server.addr},
		"default", "sandbox", resolved, local,
	)
	require.NoError(t, err)

	got, err := os.ReadFile(local)
	require.NoError(t, err)
	assert.Equal(t, "hello\n", string(got))
}

func TestDownloadTransportDirectory(t *testing.T) {
	root := "/sandbox"
	resolved := "/sandbox/work/skills"
	archive := makeTestTar(t, []testTarEntry{
		{name: "./", mode: 0o755, typeflag: tar.TypeDir},
		{name: "./skill.md", mode: 0o644, typeflag: tar.TypeReg, content: "# Skill\n"},
	})
	server := startUploadTestServer(t, t.TempDir(), uploadKindMissing)
	server.execCommand = downloadExecHandler(root, resolved, sandboxSourceDirectory, archive)

	local := filepath.Join(t.TempDir(), "skills")
	transport := &defaultSSHTransport{}
	err := transport.download(
		context.Background(),
		&pb.CreateSshSessionResponse{HostKeyFingerprint: server.fingerprint},
		uploadTunnel{addr: server.addr},
		"default", "sandbox", resolved, local,
	)
	require.NoError(t, err)

	got, err := os.ReadFile(filepath.Join(local, "skill.md"))
	require.NoError(t, err)
	assert.Equal(t, "# Skill\n", string(got))
}

func TestDownloadTransportRefusesWorkspaceEscape(t *testing.T) {
	server := startUploadTestServer(t, t.TempDir(), uploadKindMissing)
	server.execCommand = downloadExecHandler("/sandbox", "/etc/passwd", sandboxSourceFile, nil)

	transport := &defaultSSHTransport{}
	err := transport.download(
		context.Background(),
		&pb.CreateSshSessionResponse{HostKeyFingerprint: server.fingerprint},
		uploadTunnel{addr: server.addr},
		"default", "sandbox", "/sandbox/../../etc/passwd", filepath.Join(t.TempDir(), "passwd"),
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "outside the sandbox workspace")
}

func downloadExecHandler(root, resolved, kind string, archive []byte) func(string, ssh.Channel) error {
	return func(command string, channel ssh.Channel) error {
		switch {
		case strings.HasPrefix(command, "pwd -P && if [ -e "):
			_, err := fmt.Fprintf(channel, "%s\n%s\n", root, resolved)
			return err
		case strings.HasPrefix(command, "if [ -d "):
			_, err := io.WriteString(channel, kind)
			return err
		case strings.HasPrefix(command, "tar cf -"):
			_, err := channel.Write(archive)
			return err
		default:
			return fmt.Errorf("unexpected command %q", command)
		}
	}
}

type testTarEntry struct {
	name     string
	mode     int64
	typeflag byte
	content  string
}

func makeTestTar(t *testing.T, entries []testTarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := tar.NewWriter(&buf)
	for _, entry := range entries {
		header := &tar.Header{
			Name:     entry.name,
			Mode:     entry.mode,
			Size:     int64(len(entry.content)),
			Typeflag: entry.typeflag,
		}
		require.NoError(t, writer.WriteHeader(header))
		if entry.content != "" {
			_, err := writer.Write([]byte(entry.content))
			require.NoError(t, err)
		}
	}
	require.NoError(t, writer.Close())
	return buf.Bytes()
}
