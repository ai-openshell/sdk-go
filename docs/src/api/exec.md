# Exec

Accessor: `client.Exec()`

Execute commands in a sandbox with three modes: one-shot (`Run`), streaming
(`Stream`), or interactive terminal (`Interactive`).

## Run

Execute a command and collect all output into a single result.

```go
result, err := client.Exec().Run(ctx, "default", "sbx-123", []string{"ls", "-la"})
if err != nil {
    log.Fatal(err)
}

fmt.Println("Exit code:", result.ExitCode)
fmt.Println("Stdout:", result.Stdout)
fmt.Println("Stderr:", result.Stderr)
```

The SDK collects all streamed events, assembles stdout/stderr, and returns a single `ExecResult`.

`ExecResult` contains the complete output after the command finishes:

| Field      | Type   | Description                  |
|------------|--------|------------------------------|
| `Stdout`   | string | Captured standard output     |
| `Stderr`   | string | Captured standard error      |
| `ExitCode` | int    | Process exit code            |

### Standard input

Set `ExecOptions.Stdin` with `Run` or `Stream` to send data to the command's
standard input. The gateway writes the payload and then closes stdin. When
`Stdin` is nil or empty, the command sees EOF immediately. This lets you pass
larger inputs, such as a script, without putting them on the command line.
`Interactive` returns `ErrorInvalidArgument` for a non-empty `Stdin` payload.
Send interactive input with the session's `Write` method.

Requests that fit in the gateway's 1 MiB gRPC message limit carry stdin in the
exec request. For larger requests, the SDK streams stdin without allocating a
TTY, so stdout and stderr stay separate. Before contacting the gateway, `Run`
and `Stream` return `ErrorInvalidArgument` if stdin exceeds 4 MiB or if the
serialized start message, which carries the command and its options without
stdin, exceeds 1 MiB.

**Commands that exit early.** Commands such as `head` and `grep -q` can exit
successfully after reading only part of stdin. If the RPC ends cleanly before
the SDK submits all stdin frames, `Run` and `Stream.Next` return `ErrorConflict`
with the number of bytes submitted. `Run` returns no result. With `Stream`,
chunks already read are available to the caller, and `ExitCode` returns an
error. After receiving the exit event, the SDK waits for the gateway to finish
the RPC before reporting the exit code. If the gateway returns a failing RPC
status, the SDK reports that status.

```go
result, err := client.Exec().Run(ctx, "default", "sbx-123", []string{"sh", "-c", "cat > /tmp/input.txt"},
    v1.ExecOptions{Stdin: []byte("hello\n")})
```

## Stream

Execute a command and process output chunks as they arrive.

```go
stream, err := client.Exec().Stream(ctx, "default", "sbx-123", []string{"tail", "-f", "/var/log/app.log"})
if err != nil {
    log.Fatal(err)
}
defer stream.Close()

for {
    chunk, err := stream.Next()
    if err == io.EOF {
        break
    }
    if err != nil {
        log.Fatal(err)
    }

    if chunk.Stream == v1.StreamStdout {
        fmt.Print(string(chunk.Data))
    }
}

exitCode, err := stream.ExitCode()
if err != nil {
    log.Fatal(err)
}
fmt.Println("Exited with:", exitCode)
```

## Interactive

Open a bidirectional terminal session with a command.

```go
session, err := client.Exec().Interactive(ctx, "default", "sbx-123", []string{"/bin/bash"}, 80, 24)
if err != nil {
    log.Fatal(err)
}
defer session.Close()

// Send input
_, err = session.Write([]byte("echo hello\n"))
if err != nil {
    log.Fatal(err)
}

// Read output
buf := make([]byte, 4096)
n, err := session.Read(buf)
if err != nil {
    log.Fatal(err)
}
fmt.Print(string(buf[:n]))

// Handle terminal resize
if err := session.Resize(120, 40); err != nil {
    log.Fatal(err)
}

// Get exit code after session ends
exitCode, err := session.ExitCode()
if err != nil {
    log.Fatal(err)
}
fmt.Println("Exited with:", exitCode)
```

The SDK wraps the bidirectional stream as an `InteractiveSession` with `Read`/`Write`/`Resize` methods.

## ExecStream

`ExecStream` provides an iterator interface over command output chunks. Call `Next()` repeatedly to receive output as it is produced. When the command finishes, `Next()` returns `io.EOF`.

```go
type ExecStream interface {
    Next() (*ExecChunk, error)
    ExitCode() (int, error)
    Close() error
}
```

| Method     | Description                                                    |
|------------|----------------------------------------------------------------|
| `Next`     | Returns the next output chunk. Returns `io.EOF` when done.    |
| `ExitCode` | Returns the process exit code. Call after `Next` returns `io.EOF`. |
| `Close`    | Releases the underlying stream resources.                      |

## InteractiveSession

`InteractiveSession` implements `io.Reader` and `io.Writer` for bidirectional communication with a running process. Use it for terminal emulation, REPL interaction, or any command that requires ongoing input.

```go
type InteractiveSession interface {
    Read(p []byte) (int, error)
    Write(p []byte) (int, error)
    Resize(cols, rows uint32) error
    ExitCode() (int, error)
    Close() error
}
```

| Method     | Description                                                         |
|------------|---------------------------------------------------------------------|
| `Read`     | Reads output from the process into the provided buffer.             |
| `Write`    | Sends input to the process.                                         |
| `Resize`   | Updates the terminal dimensions (columns and rows).                 |
| `ExitCode` | Waits for final gRPC status; returns any observed exit code alongside a later stream error. |
| `Close` | Aborts the RPC and releases resources. |

SDK sessions also implement the optional `InteractiveSessionControl` interface,
which embeds `InteractiveSession` and adds `CloseWrite() error` and `Cancel() error`.
Existing custom implementations only need the original methods above.

Call `CloseInteractiveInput(session)` to end stdin and resize input without
cancelling output. It invokes `CloseWrite()` when supported; otherwise it returns
`ErrorUnimplemented` without closing the session. Call `CancelInteractive(session)`
to invoke `Cancel()` when supported, falling back to `Close()` for legacy sessions.
The SDK's close and cancel methods are idempotent.

Drain `Read` concurrently with waiting for `ExitCode`; bounded output buffers can
otherwise prevent completion. After input closure, writes and resizes return
`io.ErrClosedPipe`. Request EOF is not equivalent to a terminal Ctrl-D keystroke.
After the RPC has ended, writes and resizes return its error, or `io.EOF` if it
succeeded.

## ExecChunk

Each chunk from `ExecStream.Next()` carries a segment of process output along with which stream it came from.

```go
type ExecChunk struct {
    Data   []byte
    Stream StreamType
}
```

| Field    | Type       | Description                                       |
|----------|------------|---------------------------------------------------|
| `Data`   | `[]byte`   | Raw output bytes from the process.                |
| `Stream` | StreamType | Either `StreamStdout` or `StreamStderr`.          |

See also: [Error Handling](../error-handling.md), [Testing](../testing.md)
