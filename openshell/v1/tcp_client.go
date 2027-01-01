// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/ai-openshell/sdk-go/openshell/v1/internal/converter"
	"github.com/ai-openshell/sdk-go/openshell/v1/internal/options"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/status"
)

type tcpClient struct {
	client    pb.OpenShellClient
	sandboxes SandboxInterface
	ssh       SSHInterface
}

func newTCPClient(conn grpc.ClientConnInterface, sandboxes SandboxInterface, ssh SSHInterface) *tcpClient {
	return &tcpClient{client: pb.NewOpenShellClient(conn), sandboxes: sandboxes, ssh: ssh}
}

func (t *tcpClient) Forward(ctx context.Context, workspace, sandboxName string, port uint32, opts ...ForwardOption) (io.ReadWriteCloser, error) {
	if sandboxName == "" {
		return nil, &StatusError{Code: ErrorInvalidArgument, Message: "sandbox name must not be empty"}
	}
	if port == 0 || port > 65535 {
		return nil, &StatusError{
			Code:    ErrorInvalidArgument,
			Message: fmt.Sprintf("port must be in range 1-65535, got %d", port),
		}
	}
	owner, err := sandboxOwner(ctx, t.sandboxes, workspace, sandboxName)
	if err != nil {
		return nil, err
	}

	var cfg forwardConfig
	options.Apply(&cfg, opts)

	initFrame := &pb.TcpForwardFrame{
		Payload: &pb.TcpForwardFrame_Init{
			Init: &pb.TcpForwardInit{
				Sandbox:   sandboxName,
				Workspace: workspace,
				ServiceId: cfg.serviceID,
				Target: &pb.TcpForwardInit_Tcp{
					Tcp: &pb.TcpRelayTarget{
						Host: "127.0.0.1",
						Port: port,
					},
				},
			},
		},
	}

	streamCtx, cancel := context.WithCancel(ctx)
	stream, err := openBidiRouted(streamCtx, owner, initFrame, t.client.ForwardTcp) //nolint:revive // proto-generated method name
	if err != nil {
		cancel()
		return nil, converter.FromGRPCError(err)
	}

	conn := &tcpForwardConn{
		stream:    stream,
		streamCtx: streamCtx,
		cancel:    cancel,
		dataCh:    make(chan []byte, 64),
		ended:     make(chan struct{}),
		done:      make(chan struct{}),
	}
	go conn.readLoop()
	return conn, nil
}

func (t *tcpClient) Listen(ctx context.Context, workspace, sandboxName string, remotePort uint32, localPort uint32, opts ...ListenOption) (ForwardListener, error) {
	if sandboxName == "" {
		return nil, &StatusError{Code: ErrorInvalidArgument, Message: "sandbox name must not be empty"}
	}
	if remotePort == 0 || remotePort > 65535 {
		return nil, &StatusError{
			Code:    ErrorInvalidArgument,
			Message: fmt.Sprintf("port must be in range 1-65535, got %d", remotePort),
		}
	}
	if localPort > 65535 {
		return nil, &StatusError{
			Code:    ErrorInvalidArgument,
			Message: fmt.Sprintf("local port must be in range 0-65535, got %d", localPort),
		}
	}

	cfg := listenConfig{
		bindAddress:          "127.0.0.1",
		halfCloseIdleTimeout: defaultHalfCloseIdleTimeout,
	}
	options.Apply(&cfg, opts)
	if cfg.halfCloseIdleTimeout < 0 {
		return nil, &StatusError{
			Code:    ErrorInvalidArgument,
			Message: "half-close idle timeout must not be negative",
		}
	}

	if cfg.useSSHTunnel && t.ssh == nil {
		return nil, &StatusError{
			Code:    ErrorInvalidArgument,
			Message: "WithSSHTunnel requires an SSH client, but none is available",
		}
	}

	addr := net.JoinHostPort(cfg.bindAddress, strconv.FormatUint(uint64(localPort), 10))
	inner, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, fmt.Errorf("listen on %s: %w", addr, err)
	}

	listenCtx, cancel := context.WithCancel(ctx)
	tl := &tunnelListener{
		inner:       inner,
		ctx:         listenCtx,
		cancel:      cancel,
		tcp:         t,
		ssh:         t.ssh,
		workspace:   workspace,
		sandboxName: sandboxName,
		remotePort:  remotePort,
		cfg:         cfg,
	}

	// Context-watcher: if the parent context is cancelled, close the listener.
	go func() {
		<-listenCtx.Done()
		_ = tl.Close()
	}()

	// The listener is a forwarding lifecycle handle: it owns acceptance and
	// bridging. Callers only dial Addr() and close the handle when finished.
	tl.wg.Add(1)
	go tl.acceptLoop()

	return tl, nil
}

// tunnelListener implements net.Listener. It accepts local TCP connections
// and bridges each one to a sandbox port via Forward (or Tunnel in SSH mode).
type tunnelListener struct {
	inner       net.Listener
	ctx         context.Context
	cancel      context.CancelFunc
	tcp         *tcpClient
	ssh         SSHInterface
	workspace   string
	sandboxName string
	remotePort  uint32
	cfg         listenConfig
	wg          sync.WaitGroup
	mu          sync.Mutex
	closing     bool
	closeOnce   sync.Once
	closeErr    error
}

// acceptLoop accepts local connections and hands each one to its own
// goroutine, so a slow or hung tunnel setup never delays other clients.
func (tl *tunnelListener) acceptLoop() {
	defer tl.wg.Done()
	for {
		conn, err := tl.inner.Accept()
		if err != nil {
			return
		}

		tl.mu.Lock()
		if tl.closing {
			tl.mu.Unlock()
			_ = conn.Close()
			return
		}
		tl.wg.Add(1)
		tl.mu.Unlock()
		go tl.serve(conn)
	}
}

// openTunnel establishes a tunnel to the sandbox port, over SSH or ForwardTcp.
func (tl *tunnelListener) openTunnel() (io.ReadWriteCloser, error) {
	if tl.cfg.useSSHTunnel && tl.ssh != nil {
		var opts []TunnelOption
		if tl.cfg.serviceID != "" {
			opts = append(opts, WithTunnelServiceID(tl.cfg.serviceID))
		}
		return tl.ssh.Tunnel(tl.ctx, tl.workspace, tl.sandboxName, tl.remotePort, opts...)
	}
	var opts []ForwardOption
	if tl.cfg.serviceID != "" {
		opts = append(opts, WithForwardServiceID(tl.cfg.serviceID))
	}
	return tl.tcp.Forward(tl.ctx, tl.workspace, tl.sandboxName, tl.remotePort, opts...)
}

// serve sets up the tunnel for one local connection and bridges the two.
// It runs in its own goroutine and decrements the WaitGroup on exit.
func (tl *tunnelListener) serve(local net.Conn) {
	defer tl.wg.Done()
	tunnel, err := tl.openTunnel()
	if err != nil {
		_ = local.Close()
		return
	}
	if tl.ctx.Err() != nil {
		_ = local.Close()
		_ = tunnel.Close()
		return
	}
	tl.bridge(local, tunnel)
}

// bridge copies data bidirectionally between the local connection and the
// tunnel. A clean local EOF half-closes the tunnel's write side so the client
// can still receive the response. Tunnel EOF means the RPC has finished;
// after delivering the response, close both sides to unblock the local read.
// Errors, listener cancellation, and the half-close idle limit close both sides.
func (tl *tunnelListener) bridge(local net.Conn, tunnel io.ReadWriteCloser) {
	closeBoth := sync.OnceFunc(func() {
		_ = local.Close()
		_ = tunnel.Close()
	})
	defer closeBoth()

	done := make(chan struct{})
	defer close(done)
	uploadDone := make(chan struct{})
	reply := &tcpReplyWriter{conn: local, idleTimeout: tl.cfg.halfCloseIdleTimeout}
	// Local reads and writes do not observe context cancellation. Close both
	// sides explicitly on cancellation or after an idle half-close drain.
	go func() {
		var timer *time.Timer
		var timerCh <-chan time.Time
		uploadFinished := (<-chan struct{})(uploadDone)
		defer func() {
			if timer != nil {
				timer.Stop()
			}
		}()
		for {
			select {
			case <-tl.ctx.Done():
				closeBoth()
				return
			case <-done:
				return
			case <-uploadFinished:
				uploadFinished = nil
				if tl.cfg.halfCloseIdleTimeout > 0 {
					if err := reply.startDrain(); err != nil {
						closeBoth()
						return
					}
					timer = time.NewTimer(tl.cfg.halfCloseIdleTimeout)
					timerCh = timer.C
				}
			case <-timerCh:
				remaining, writing := reply.idleState()
				if writing {
					// The write deadline exposes partial progress. Let Write
					// decide whether to retry instead of racing its return.
					timer.Reset(tl.cfg.halfCloseIdleTimeout)
					continue
				}
				if remaining > 0 {
					timer.Reset(remaining)
					continue
				}
				closeBoth()
				return
			}
		}
	}()

	go func() {
		defer close(uploadDone)
		_, err := io.Copy(tunnel, local)
		if err == nil {
			err = halfClose(tunnel)
		}
		// io.EOF or a StatusError from a tunnel write means the RPC has already
		// ended. The rest of the reply may still be queued, so the download side
		// closes.
		var rpcErr *StatusError
		if err != nil && !errors.Is(err, io.EOF) && !errors.As(err, &rpcErr) {
			closeBoth()
		}
	}()

	var dst io.Writer = local
	if tl.cfg.halfCloseIdleTimeout > 0 {
		dst = reply
	}
	if _, err := io.Copy(dst, tunnel); err == nil && halfClose(local) == nil {
		// Closing a socket that has unread input resets it, and the client can
		// lose the end of the reply. Discard what it still sends for a moment.
		_ = tunnel.Close()
		_ = local.SetReadDeadline(time.Now().Add(lingerTimeout))
		<-uploadDone
		_, _ = io.Copy(io.Discard, local)
	}
	closeBoth()
	<-uploadDone
}

// tcpReplyWriter uses socket deadlines to expose progress inside a blocked
// write. After local EOF, partial timeout writes renew the idle interval and
// retry only the unwritten suffix. A zero-progress timeout ends the bridge.
type tcpReplyWriter struct {
	conn        net.Conn
	idleTimeout time.Duration
	mu          sync.Mutex
	draining    bool
	writing     bool
	lastWrite   time.Time
}

func (w *tcpReplyWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	w.writing = true
	w.mu.Unlock()
	defer func() {
		w.mu.Lock()
		w.writing = false
		w.mu.Unlock()
	}()

	total := 0
	for len(p) > 0 {
		w.mu.Lock()
		var err error
		if w.draining {
			err = w.conn.SetWriteDeadline(w.lastWrite.Add(w.idleTimeout))
		}
		w.mu.Unlock()
		if err != nil {
			return total, err
		}

		n, err := w.conn.Write(p)
		total += n
		p = p[n:]
		w.mu.Lock()
		if n > 0 {
			w.lastWrite = time.Now()
		}
		draining := w.draining
		w.mu.Unlock()
		if err != nil {
			var netErr net.Error
			if !draining || n == 0 || !errors.As(err, &netErr) || !netErr.Timeout() {
				return total, err
			}
		} else if n == 0 {
			return total, io.ErrShortWrite
		}
	}
	return total, nil
}

func (w *tcpReplyWriter) startDrain() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.draining = true
	w.lastWrite = time.Now()
	// This also bounds a write that was already pending when upload ended.
	return w.conn.SetWriteDeadline(w.lastWrite.Add(w.idleTimeout))
}

func (w *tcpReplyWriter) idleState() (remaining time.Duration, writing bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.idleTimeout - time.Since(w.lastWrite), w.writing
}

// lingerTimeout bounds how long a finished forward waits for its local client
// to stop sending.
const lingerTimeout = 500 * time.Millisecond

// halfClose shuts down the write side and leaves reads open. Writers that
// cannot half-close are closed outright so the peer still observes EOF.
func halfClose(w io.Writer) error {
	if cw, ok := w.(interface{ CloseWrite() error }); ok {
		return cw.CloseWrite()
	}
	if c, ok := w.(io.Closer); ok {
		return c.Close()
	}
	return nil
}

// Close stops the listener from accepting new connections, cancels all
// active tunnels, and blocks until all bridge goroutines finish.
func (tl *tunnelListener) Close() error {
	tl.closeOnce.Do(func() {
		tl.mu.Lock()
		tl.closing = true
		tl.mu.Unlock()
		tl.closeErr = tl.inner.Close()
		tl.cancel()
		tl.wg.Wait()
	})
	return tl.closeErr
}

// Addr returns the listener's network address (the bound local address).
func (tl *tunnelListener) Addr() net.Addr {
	return tl.inner.Addr()
}

// tcpForwardConn wraps a bidirectional TcpForwardFrame stream into an
// io.ReadWriteCloser. A background goroutine owns the Recv loop and routes
// data frames to dataCh. Read and Write may be called from different
// goroutines, but multiple concurrent Read callers are not supported.
type tcpForwardConn struct {
	stream      grpc.BidiStreamingClient[pb.TcpForwardFrame, pb.TcpForwardFrame]
	streamCtx   context.Context
	cancel      context.CancelFunc
	sendMu      sync.Mutex
	writeClosed bool
	writeErr    error
	dataCh      chan []byte
	endOnce     sync.Once
	ended       chan struct{} // closed when Send reports that the RPC has ended
	rest        []byte        // data after dataCh, set before dataCh is closed
	done        chan struct{}
	errOnce     sync.Once
	err         error
	buf         []byte
}

func (c *tcpForwardConn) setErr(err error) {
	c.errOnce.Do(func() { c.err = err })
}

func (c *tcpForwardConn) readLoop() {
	defer close(c.dataCh)
	defer close(c.done)
	for {
		frame, err := c.stream.Recv()
		if err != nil {
			if err != io.EOF {
				c.setErr(converter.FromGRPCError(err))
			}
			return
		}
		data := frame.GetData()
		if data == nil {
			continue
		}
		if len(c.rest) > 0 {
			c.rest = append(c.rest, data...)
			continue
		}
		dataCopy := make([]byte, len(data))
		copy(dataCopy, data)
		select {
		case c.dataCh <- dataCopy:
		case <-c.ended:
			c.rest = dataCopy
		case <-c.streamCtx.Done():
			// dataCopy is lost, so Read must not end with a clean EOF.
			c.setErr(converter.FromGRPCError(status.FromContextError(c.streamCtx.Err()).Err()))
			return
		}
	}
}

func (c *tcpForwardConn) Read(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if len(c.buf) > 0 {
		n := copy(p, c.buf)
		c.buf = c.buf[n:]
		return n, nil
	}

	data, ok := <-c.dataCh
	if !ok {
		data, c.rest = c.rest, nil
	}
	if !ok && len(data) == 0 {
		if c.err != nil {
			return 0, c.err
		}
		return 0, io.EOF
	}
	n := copy(p, data)
	if n < len(data) {
		c.buf = append(c.buf, data[n:]...)
	}
	return n, nil
}

func (c *tcpForwardConn) Write(p []byte) (int, error) {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	if c.writeClosed {
		if c.writeErr != nil {
			return 0, c.writeErr
		}
		return 0, io.ErrClosedPipe
	}
	n, err := sendChunks(p, func(data []byte) error {
		return c.stream.Send(&pb.TcpForwardFrame{
			Payload: &pb.TcpForwardFrame_Data{Data: data},
		})
	})
	return n, c.sendError(err)
}

// sendError replaces the io.EOF that Send returns once the RPC has ended with
// the RPC's own error. It stays io.EOF if the RPC succeeded. The status comes
// after any data still in the transport, so readLoop moves that data to rest
// instead of waiting for Read.
func (c *tcpForwardConn) sendError(err error) error {
	if err != io.EOF {
		return err
	}
	c.endOnce.Do(func() { close(c.ended) })
	<-c.done
	if c.err != nil {
		return c.err
	}
	return io.EOF
}

// CloseWrite half-closes the upload side. The reply path stays open.
func (c *tcpForwardConn) CloseWrite() error {
	c.sendMu.Lock()
	defer c.sendMu.Unlock()
	return c.closeSendLocked()
}

func (c *tcpForwardConn) closeSendLocked() error {
	if c.writeClosed {
		return c.writeErr
	}
	c.writeClosed = true
	c.writeErr = c.stream.CloseSend()
	return c.writeErr
}

func (c *tcpForwardConn) Close() error {
	if !c.sendMu.TryLock() {
		// A Write that needs several messages can block until the peer reads.
		// Cancel the stream so it returns and releases sendMu.
		c.cancel()
		c.sendMu.Lock()
	}
	err := c.closeSendLocked()
	c.sendMu.Unlock()
	c.cancel()
	<-c.done
	return err
}
