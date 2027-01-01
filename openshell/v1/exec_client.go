// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"
	"fmt"
	"io"
	"slices"
	"sync"

	"github.com/ai-openshell/sdk-go/openshell/v1/internal/converter"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const (
	execMessageLimit = 1 << 20 // Gateway limit on a single serialized protobuf message.
	execStdinLimit   = 4 << 20 // Matches the core CLI's cap on buffered stdin.
	execStdinFrame   = 4 << 10 // Matches the core CLI's chunk size and keeps frames small relative to the gRPC flow-control window.

	maxWriteChunk = execMessageLimit - 1<<10 // Leaves room for the protobuf framing around the data.
)

// sendChunks sends p in as few messages as the gateway's limit allows and
// returns how many bytes it sent. It splits no more than needed because every
// message after the first can block until the peer reads.
func sendChunks(p []byte, send func([]byte) error) (int, error) {
	sent := 0
	for chunk := range slices.Chunk(p, maxWriteChunk) {
		if err := send(chunk); err != nil {
			return sent, converter.FromGRPCError(err)
		}
		sent += len(chunk)
	}
	return sent, nil
}

type execClient struct {
	client    pb.OpenShellClient
	sandboxes SandboxInterface
}

func newExecClient(conn grpc.ClientConnInterface, sandboxes SandboxInterface) *execClient {
	return &execClient{client: pb.NewOpenShellClient(conn), sandboxes: sandboxes}
}

func (e *execClient) Run(ctx context.Context, workspace, sandboxName string, command []string, opts ...ExecOptions) (*ExecResult, error) {
	streamCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := e.openExec(streamCtx, cancel, workspace, sandboxName, command, opts)
	if err != nil {
		return nil, err
	}

	var events []*pb.ExecSandboxEvent
	for {
		ev, recvErr := stream.Recv()
		if recvErr == io.EOF {
			break
		}
		if recvErr != nil {
			return nil, converter.FromGRPCError(recvErr)
		}
		events = append(events, ev)
	}

	return converter.ExecResultFromEvents(events)
}

func (e *execClient) Stream(ctx context.Context, workspace, sandboxName string, command []string, opts ...ExecOptions) (ExecStream, error) {
	streamCtx, cancel := context.WithCancel(ctx)
	stream, err := e.openExec(streamCtx, cancel, workspace, sandboxName, command, opts)
	if err != nil {
		cancel()
		return nil, err
	}
	return &execStream{stream: stream, cancel: cancel}, nil
}

type execEventReceiver interface {
	Recv() (*pb.ExecSandboxEvent, error)
}

func (e *execClient) openExec(ctx context.Context, cancel context.CancelFunc, workspace, sandboxName string, command []string, opts []ExecOptions) (execEventReceiver, error) {
	if sandboxName == "" {
		return nil, &StatusError{Code: ErrorInvalidArgument, Message: "sandbox name must not be empty"}
	}
	var opt *ExecOptions
	if len(opts) > 0 {
		opt = &opts[0]
		if size := len(opt.Stdin); size > execStdinLimit {
			return nil, &StatusError{Code: ErrorInvalidArgument, Message: fmt.Sprintf("exec stdin size %d bytes exceeds the %d-byte limit", size, execStdinLimit)}
		}
	}
	req := converter.ExecRequestToProto(sandboxName, command, opt)
	req.WorkspaceScope = namedWorkspaceScope(workspace)

	var start *pb.ExecSandboxInput
	var stdin []byte
	if proto.Size(req) > execMessageLimit {
		stdin, req.Stdin = req.Stdin, nil
		start = &pb.ExecSandboxInput{Payload: &pb.ExecSandboxInput_Start{Start: req}}
		if size := proto.Size(start); size > execMessageLimit {
			return nil, &StatusError{Code: ErrorInvalidArgument, Message: fmt.Sprintf("exec start message size %d bytes exceeds the %d-byte limit", size, execMessageLimit)}
		}
	}

	owner, err := sandboxOwner(ctx, e.sandboxes, workspace, sandboxName)
	if err != nil {
		return nil, err
	}
	if start != nil {
		return e.openPipedExec(ctx, cancel, owner, start, stdin)
	}

	stream, err := openRouted(ctx, owner, func(ctx context.Context) (grpc.ServerStreamingClient[pb.ExecSandboxEvent], error) {
		return e.client.ExecSandbox(ctx, req)
	})
	return stream, converter.FromGRPCError(err)
}

func (e *execClient) openPipedExec(ctx context.Context, cancel context.CancelFunc, owner string, start *pb.ExecSandboxInput, stdin []byte) (*pipedExec, error) {
	stream, err := openBidiRouted(ctx, owner, start, e.client.ExecSandboxInteractive)
	if err != nil {
		return nil, converter.FromGRPCError(err)
	}
	piped := &pipedExec{stream: stream, cancel: cancel, sendDone: make(chan struct{})}
	// Input and output have independent flow control. A command can produce
	// output before it reads stdin, so send frames while the caller receives.
	go piped.sendStdin(stdin)
	return piped, nil
}

type pipedExec struct {
	stream   grpc.BidiStreamingClient[pb.ExecSandboxInput, pb.ExecSandboxEvent]
	cancel   context.CancelFunc
	sendDone chan struct{}
	sendErr  error
}

func (p *pipedExec) sendStdin(stdin []byte) {
	defer close(p.sendDone)
	for offset := 0; offset < len(stdin); {
		end := min(offset+execStdinFrame, len(stdin))
		input := &pb.ExecSandboxInput{Payload: &pb.ExecSandboxInput_Stdin{Stdin: stdin[offset:end]}}
		if err := p.stream.Send(input); err != nil {
			// A send-side EOF only means the RPC stopped accepting writes.
			// Exposing it as a cause would make this error look like a clean read EOF.
			if err == io.EOF {
				err = nil
			}
			p.sendErr = &StatusError{
				Code:    ErrorConflict,
				Message: fmt.Sprintf("exec stdin transmission stopped after submitting %d of %d bytes; the command may have received partial input", offset, len(stdin)),
				Cause:   err,
			}
			return
		}
		offset = end
	}
	p.sendErr = p.stream.CloseSend()
}

func (p *pipedExec) Recv() (*pb.ExecSandboxEvent, error) {
	event, err := p.stream.Recv()
	if err == nil && event.GetExit() != nil {
		// Check the final RPC status before exposing Exit to either caller.
		_, err = p.stream.Recv()
		if err == nil {
			p.cancel()
			return nil, &StatusError{Code: ErrorInternal, Message: "received event after exit"}
		}
		if err != io.EOF {
			return nil, err
		}
	}
	if err == io.EOF {
		<-p.sendDone
		if p.sendErr != nil {
			return nil, p.sendErr
		}
		if event != nil {
			return event, nil
		}
	}
	return event, err
}

func (e *execClient) Interactive(ctx context.Context, workspace, sandboxName string, command []string, cols, rows uint32, opts ...ExecOptions) (InteractiveSession, error) {
	if sandboxName == "" {
		return nil, &StatusError{Code: ErrorInvalidArgument, Message: "sandbox name must not be empty"}
	}
	var opt *ExecOptions
	if len(opts) > 0 {
		opt = &opts[0]
		if len(opt.Stdin) > 0 {
			return nil, &StatusError{Code: ErrorInvalidArgument, Message: "Interactive does not accept ExecOptions.Stdin. Send input with the session's Write method"}
		}
	}
	owner, err := sandboxOwner(ctx, e.sandboxes, workspace, sandboxName)
	if err != nil {
		return nil, err
	}

	startReq := converter.ExecInteractiveRequestToProto(sandboxName, command, cols, rows, opt)
	startReq.WorkspaceScope = namedWorkspaceScope(workspace)

	streamCtx, cancel := context.WithCancel(ctx)
	start := &pb.ExecSandboxInput{Payload: &pb.ExecSandboxInput_Start{Start: startReq}}
	stream, err := openBidiRouted(streamCtx, owner, start, e.client.ExecSandboxInteractive)
	if err != nil {
		cancel()
		return nil, converter.FromGRPCError(err)
	}

	return newInteractiveSession(streamCtx, cancel, stream), nil
}

// execStream exposes exec events through the ExecStream interface.
type execStream struct {
	stream   execEventReceiver
	cancel   context.CancelFunc
	exitCode int
	exited   bool
	hasExit  bool
}

func (s *execStream) Next() (*ExecChunk, error) {
	if s.exited {
		return nil, io.EOF
	}

	ev, err := s.stream.Recv()
	if err == io.EOF {
		return nil, io.EOF
	}
	if err != nil {
		return nil, converter.FromGRPCError(err)
	}

	chunk, code, convErr := converter.ExecChunkFromEvent(ev)
	if convErr != nil {
		return nil, convErr
	}
	if chunk != nil {
		return chunk, nil
	}
	// nil chunk with no error means exit event
	s.exitCode = code
	s.exited = true
	s.hasExit = true
	return nil, io.EOF
}

func (s *execStream) ExitCode() (int, error) {
	if !s.exited {
		for {
			_, err := s.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return -1, err
			}
		}
	}
	if !s.hasExit {
		return -1, &StatusError{Code: ErrorInternal, Message: "stream ended without exit event"}
	}
	return s.exitCode, nil
}

func (s *execStream) Close() error {
	if s.cancel != nil {
		s.cancel()
	}
	return nil
}

// interactiveSession wraps a bidirectional streaming RPC into the InteractiveSession interface.
// A background goroutine owns the Recv loop and routes events to dataCh (for Read)
// and publishes the final exit/status through done, preventing concurrent Recv calls.
type interactiveSession struct {
	stream        grpc.BidiStreamingClient[pb.ExecSandboxInput, pb.ExecSandboxEvent]
	cancel        context.CancelFunc
	sendMu        sync.Mutex
	inputClosed   bool
	inputCloseErr error
	closeOnce     sync.Once
	closeErr      error
	dataCh        chan []byte
	endOnce       sync.Once
	ended         chan struct{} // closed when Send reports that the RPC has ended
	rest          []byte        // output after dataCh, set before dataCh is closed
	done          chan struct{}
	errOnce       sync.Once
	err           error
	buf           []byte

	exitCode    int
	hasExitCode bool
}

func newInteractiveSession(ctx context.Context, cancel context.CancelFunc, stream grpc.BidiStreamingClient[pb.ExecSandboxInput, pb.ExecSandboxEvent]) *interactiveSession {
	s := &interactiveSession{
		stream: stream,
		cancel: cancel,
		dataCh: make(chan []byte, 64),
		ended:  make(chan struct{}),
		done:   make(chan struct{}),
	}
	go s.readLoop(ctx)
	return s
}

func (s *interactiveSession) setErr(err error) {
	s.errOnce.Do(func() { s.err = err })
}

func (s *interactiveSession) readLoop(ctx context.Context) {
	defer s.cancel()
	defer close(s.dataCh)
	defer close(s.done)
	for {
		ev, err := s.stream.Recv()
		if err != nil {
			if err != io.EOF {
				s.setErr(converter.FromGRPCError(err))
			} else if ctx.Err() != nil {
				s.setErr(converter.FromGRPCError(status.FromContextError(ctx.Err()).Err()))
			} else if !s.hasExitCode {
				s.setErr(&StatusError{Code: ErrorInternal, Message: "stream ended without exit event"})
			}
			return
		}

		if s.hasExitCode {
			s.setErr(&StatusError{Code: ErrorInternal, Message: "received event after exit"})
			return
		}
		chunk, code, convErr := converter.ExecChunkFromEvent(ev)
		if convErr != nil {
			s.setErr(convErr)
			return
		}
		// nil chunk with no error means exit event
		if chunk == nil {
			s.exitCode = code
			s.hasExitCode = true
			continue
		}
		if len(s.rest) > 0 {
			s.rest = append(s.rest, chunk.Data...)
			continue
		}
		select {
		case s.dataCh <- chunk.Data:
		case <-s.ended:
			s.rest = chunk.Data
		case <-ctx.Done():
			s.setErr(converter.FromGRPCError(status.FromContextError(ctx.Err()).Err()))
			return
		}
	}
}

func (s *interactiveSession) Read(p []byte) (int, error) {
	if len(s.buf) > 0 {
		n := copy(p, s.buf)
		s.buf = s.buf[n:]
		return n, nil
	}

	data, ok := <-s.dataCh
	if !ok {
		data, s.rest = s.rest, nil
	}
	if !ok && len(data) == 0 {
		if s.err != nil {
			return 0, s.err
		}
		return 0, io.EOF
	}
	n := copy(p, data)
	if n < len(data) {
		s.buf = append(s.buf, data[n:]...)
	}
	return n, nil
}

func (s *interactiveSession) Write(p []byte) (int, error) {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if s.inputClosed {
		return 0, io.ErrClosedPipe
	}
	n, err := sendChunks(p, func(data []byte) error {
		return s.stream.Send(&pb.ExecSandboxInput{
			Payload: &pb.ExecSandboxInput_Stdin{Stdin: data},
		})
	})
	return n, s.sendError(err)
}

// sendError replaces the io.EOF that Send returns once the RPC has ended with
// the RPC's own error. It stays io.EOF if the RPC succeeded. The status comes
// after any output still in the transport, so readLoop moves that output to
// rest instead of waiting for Read.
func (s *interactiveSession) sendError(err error) error {
	if err != io.EOF {
		return err
	}
	s.endOnce.Do(func() { close(s.ended) })
	<-s.done
	if s.err != nil {
		return s.err
	}
	return io.EOF
}

func (s *interactiveSession) Resize(cols, rows uint32) error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if s.inputClosed {
		return io.ErrClosedPipe
	}
	err := s.stream.Send(&pb.ExecSandboxInput{
		Payload: &pb.ExecSandboxInput_Resize{
			Resize: &pb.ExecSandboxWindowResize{
				Cols: cols,
				Rows: rows,
			},
		},
	})
	return s.sendError(converter.FromGRPCError(err))
}

func (s *interactiveSession) ExitCode() (int, error) {
	<-s.done
	if s.hasExitCode {
		return s.exitCode, s.err
	}
	return -1, s.err
}

func (s *interactiveSession) CloseWrite() error {
	s.sendMu.Lock()
	defer s.sendMu.Unlock()
	if !s.inputClosed {
		s.inputClosed = true
		s.inputCloseErr = s.stream.CloseSend()
	}
	return s.inputCloseErr
}

func (s *interactiveSession) Cancel() error {
	s.closeOnce.Do(func() {
		// Cancel before taking sendMu so a blocked Write can release it.
		s.cancel()
		s.closeErr = s.CloseWrite()
		<-s.done
	})
	return s.closeErr
}

func (s *interactiveSession) Close() error {
	return s.Cancel()
}
