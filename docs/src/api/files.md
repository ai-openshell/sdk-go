# Files

Accessor: `client.Files()`

`FileInterface` uses the gateway's sandbox SSH relay. **Upload is implemented**;
**download is not yet implemented** and returns `v1.ErrTransportNotAvailable`.

Both operations resolve the sandbox and create a short-lived SSH session. The
SDK verifies the sandbox host key against the fingerprint the gateway returns
in `CreateSshSession`. The session is revoked after the transfer.

## Upload

`Upload` sends one regular local file through the supervisor's
`openshell-upload-v1` subsystem. The supervisor extracts a tar archive into the
destination and reports progress with an SSH credit window, so a large file is
streamed rather than buffered in memory.

```go
err := client.Files().Upload(ctx, "default", "sandbox-123", "./data/config.yaml", "/sandbox/config.yaml")
if err != nil {
    log.Fatal(err)
}
```

Destination behavior matches the OpenShell CLI:

- A path ending in `/` is a directory; the file keeps its local basename.
- A top-level path such as `/sandbox` is treated as an existing directory.
- Any other path is probed in the sandbox. If it is an existing directory, the
  file is placed inside it; if it is a file or missing, the file is written at
  that exact path.

The local path must be a regular file. Directory uploads are not part of the
`FileInterface` contract yet.

The sandbox supervisor must support `openshell-upload-v1`. Older supervisors
reject the subsystem request with an upgrade error; the file is not sent.

## Download

`Download` still returns `v1.ErrTransportNotAvailable`; it does not contact the
gateway:

```go
err := client.Files().Download(ctx, "default", "sandbox-123", "/app/output.log", "./output.log")
if errors.Is(err, v1.ErrTransportNotAvailable) {
    // Use `openshell sandbox download` or another transfer mechanism.
}
```

See also: [Error Handling](../error-handling.md), [Testing](../testing.md)
