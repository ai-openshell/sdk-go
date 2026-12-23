# Refresh

Accessor: `client.Providers().Refresh()`

Manage credential refresh schedules for provider profiles. Configure automatic
rotation of API keys and monitor refresh status.

## GetStatus

Check the refresh status for a specific provider credential.

```go
statuses, err := client.Providers().Refresh().GetStatus(ctx, "default", "openai", "default")
if err != nil {
    log.Fatal(err)
}
for _, s := range statuses {
    fmt.Printf("Key: %s, Last refresh: %s, Next: %s\n",
        s.CredentialKey, s.LastRefreshAt, s.NextRefreshAt)
}
```

## Configure

Set up automatic credential refresh with a defined strategy and material.

```go
status, err := client.Providers().Refresh().Configure(ctx, "default", &v1.RefreshConfig{
    Provider:      "openai",
    CredentialKey:  "default",
    Strategy:       v1.RefreshStrategyOAuth2ClientCredentials,
    Material: map[string]string{
        "client_id":     "my-client-id",
        "client_secret": "my-client-secret",
        "token_url":     "https://oauth.example.com/token",
    },
    SecretMaterialKeys: []string{"client_secret"},
})
if err != nil {
    log.Fatal(err)
}
fmt.Printf("Refresh configured, next rotation: %s\n", status.NextRefreshAt)
```

### Secret material from a workspace secret

A secret material key can be supplied by a workspace secret instead of a
value: `MaterialSecrets` maps the material key to the secret's name. The
gateway requires every such key to be listed in `SecretMaterialKeys` too, so
an older gateway refuses the request rather than ignoring the reference, and
`Configure` refuses a key that is not listed before it sends anything. The
secret must be in the same workspace and must allow the effective token
endpoint (its `RefreshUse`). The returned status reports the references in
`MaterialSecrets`.

```go
status, err := client.Providers().Refresh().Configure(ctx, "default", &v1.RefreshConfig{
    Provider:      "openai",
    CredentialKey: "default",
    Strategy:      v1.RefreshStrategyOAuth2ClientCredentials,
    Material: map[string]string{
        "client_id": "my-client-id",
        "token_url": "https://oauth.example.com/token",
    },
    SecretMaterialKeys: []string{"client_secret"},
    MaterialSecrets:    map[string]string{"client_secret": "shared-oauth-client"},
})
if err != nil {
    log.Fatal(err)
}
fmt.Printf("client_secret from secret %q\n", status.MaterialSecrets["client_secret"])
```

## Rotate

Manually trigger an immediate credential rotation.

```go
status, err := client.Providers().Refresh().Rotate(ctx, "default", "openai", "default")
if err != nil {
    log.Fatal(err)
}
fmt.Printf("Rotated successfully at %s\n", status.LastRefreshAt)
```

## InlineSecrets

Copy workspace secrets referenced by a credential's refresh configuration into
provider-owned refresh material and remove the secret references.

```go
status, err := client.Providers().Refresh().InlineSecrets(ctx, "default", "openai", "default")
if err != nil {
    log.Fatal(err)
}
fmt.Printf("Refresh status: %s\n", status.Status)
```

See also: [Error Handling](../error-handling.md), [Profiles](profiles.md)
