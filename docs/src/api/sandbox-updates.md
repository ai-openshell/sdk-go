# Sandbox Updates

`client.SandboxUpdates().UpdateSandbox(ctx, workspace, name, update)` changes the
workload image, command, environment overrides, labels, or annotations of an
existing stopped sandbox. The sandbox keeps its identity and retained storage.
The gateway must enable sandbox updates, and the compute driver must support the
requested changes. The call requires a bearer credential with `sandbox:write`
and the `user` workspace role.

Read the current sandbox in its named workspace and pass its nonzero
`ResourceVersion` as `ExpectedResourceVersion`. The gateway rejects a stale
version. To retry the same logical update with durable at-most-once admission,
supply a nonzero, hyphenated UUID as `RequestID` and reuse that ID with the same
request within the replay window configured on the gateway.

```go
sandbox, err := client.Sandboxes().Get(ctx, "default", "worker")
if err != nil {
    return err
}

image := "registry.example.com/worker:v2"
updated, err := client.SandboxUpdates().UpdateSandbox(ctx, "default", "worker", v1.SandboxUpdate{
    ExpectedResourceVersion: sandbox.ResourceVersion,
    Image:                   &image,
    Environment:             map[string]string{},
})
if err != nil {
    return err
}
fmt.Println(updated.ResourceVersion)
```

A nil `Image`, `Command`, `Environment`, `Labels`, or `Annotations` leaves that
field unchanged. A supplied image must be a nonempty OCI workload image reference.
A non-nil empty `Command` restores the image-resolved default shell behavior. A
non-nil empty `Environment` clears sandbox-level overrides and retains template
defaults. Non-nil empty `Labels` and `Annotations` clear user metadata while
preserving gateway-owned keys.

The fake client exposes the same sub-client. `UpdateSandbox` returns
`Unimplemented` on an open fake and `Unavailable` after it closes.
