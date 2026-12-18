# Services

Accessor: `client.Services()`

Expose, inspect, and manage network services attached to sandboxes. Services provide
external access to ports running inside a sandbox via managed endpoints.

## Expose

Expose a port from a sandbox as a named service endpoint. Set `domain` to `true`
to assign a DNS-routable domain name to the service.

```go
endpoint, err := client.Services().Expose(ctx, "default", "my-sandbox", "web", 8080, true)
if err != nil {
    log.Fatal(err)
}
fmt.Printf("Service available at: %s\n", endpoint.URL)
```

`URL` is the preferred address: `ApplicationURL` when the gateway has a
configured application address, otherwise `GatewayURL`. Both are returned so a
caller can show either; a configured address does not mean the service is
ready yet.

Pass `ExposeServiceOptions` to set how the gateway handles the service.
`BackendHTTPVersion` selects the HTTP version on the loopback hop to the
service; set `ServiceBackendHTTPVersionHTTP2` for an HTTP/2-only backend such as
a gRPC server. Leave it zero for HTTP/1.1.

```go
endpoint, err := client.Services().Expose(ctx, "default", "my-sandbox", "grpc", 50051, false,
    v1.ExposeServiceOptions{BackendHTTPVersion: v1.ServiceBackendHTTPVersionHTTP2})
if err != nil {
    log.Fatal(err)
}
fmt.Println(endpoint.GatewayURL, endpoint.BackendHTTPVersion)
```

## List

`List` returns a lazy pager over exposed services. Use `ListAll` to collect
every page.

```go
services, err := client.Services().ListAll(ctx, "default", "my-sandbox")
if err != nil {
    log.Fatal(err)
}
for _, svc := range services {
    fmt.Printf("  %s -> port %d (%s)\n", svc.Name, svc.TargetPort, svc.URL)
}

// Platform Admin only: list services across all workspaces
allServices, err := client.Services().ListAll(ctx, "", "", v1.ListOptions{
    AllWorkspaces: true,
})
```

## Delete

Remove an exposed service. The underlying sandbox port remains accessible
internally but is no longer reachable through the service endpoint.

```go
deletion, err := client.Services().Delete(ctx, "default", "my-sandbox", "web")
if err != nil {
    log.Fatal(err)
}
```

See also: [Error Handling](../error-handling.md), [Testing](../testing.md)
