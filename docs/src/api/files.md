# Files

Accessor: `client.Files()`

`FileInterface` transfers files over the gateway's sandbox SSH relay. `Upload`,
`UploadArchive` and `Download` are implemented.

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

The local path must be a regular file. Use `UploadArchive` to deliver several
files or a directory tree in one transfer.

## UploadArchive

`UploadArchive` sends a caller-built tar archive through the supervisor's
`openshell-upload-v1` subsystem and extracts it into a remote directory. It
uses one SSH session, one upload channel and one extraction for the whole
archive, so many small files do not pay a round trip each.

```go
archive, err := os.Open("./bundle.tar")
if err != nil {
    log.Fatal(err)
}
defer archive.Close()
err = client.Files().UploadArchive(ctx, "default", "sandbox-123", "/sandbox/work", archive)
if err != nil {
    log.Fatal(err)
}
```

- The archive must be an uncompressed tar stream; entries are extracted by the
  supervisor's `tar` command into the destination directory (parent
  directories are created as the archive requires).
- The remote directory is created if it does not exist.
- Entry paths are taken as given from the archive. The SDK does not inspect
  them, so callers must include only safe relative paths.
- No destination probe runs; the archive is always extracted under the named
  directory.

The sandbox supervisor must support `openshell-upload-v1`. Older supervisors
reject the subsystem request with an upgrade error; no bytes are sent.

## Download

`Download` resolves the sandbox source path under the sandbox workspace, then
streams a tar archive from the sandbox. A file is extracted into a local staging
directory before being placed; a directory is extracted directly into the local
destination.

```go
err := client.Files().Download(ctx, "default", "sandbox-123", "/sandbox/.claude/skills", "./skills")
if err != nil {
    log.Fatal(err)
}
```

Behavior:

- The source path may be relative to the sandbox workspace or absolute. The SDK
  resolves it with `realpath` and refuses a path that resolves outside the
  workspace, including through a symlink.
- A regular file follows `cp` semantics: if the local path ends in `/` or is an
  existing directory, the file lands at `<local>/<source-basename>`; otherwise
  the local path is the exact file to write.
- A directory's contents are extracted into the local destination, which is
  created if needed. An existing non-directory destination is refused.
- The tar extraction accepts regular files and directories. Symlinks, hard links
  and other special entries are refused rather than written to the host. A
  directory download has no staging directory, so encountering one fails the
  download while entries extracted before it remain in the destination.

## Errors

`ErrTransportNotAvailable` is still returned by a build with no file transport;
the bundled default transport implements both directions. Transfer failures
retain the supervisor's exit status and stderr diagnostic.

See also: [Error Handling](../error-handling.md), [Testing](../testing.md)
