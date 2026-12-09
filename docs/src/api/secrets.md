# Secrets

Accessor: `client.Secrets()`

Workspace secrets hold values that OpenShell does not return from ordinary
resource operations. Updating a secret returns metadata only; the value is not
included in the response.

## List

Use `List` to page through secret metadata in a named workspace. The gateway
requires a bearer token with the `secret:read` scope and at least the workspace
`user` role. Results include metadata such as name, labels, and when the value
was last written (`ValueUpdatedAt`). Secret values are never returned.

```go
pager, err := client.Secrets().List("team-a", v1.ListOptions{
    PageSize:      25,
    LabelSelector: "env=dev,team=platform",
})
if err != nil {
    return err
}
for {
    page, err := pager.NextPage(ctx)
    if err != nil {
        return err
    }
    if page == nil {
        break
    }
    for _, secret := range page.Items {
        fmt.Println(secret.Name)
    }
}
```

The gateway defaults to 100 items per page and caps the size at 1000. An empty
page can still have a continuation token. To resume, pass its
`NextPageToken` as `ListOptions.PageToken` with the same workspace and label
selector. `ListAll` consumes the pager and returns the collected metadata.

For consumer tests, seed metadata with
`fakeClient.AddSecret("team-a", &v1.Secret{Name: "test-secret"})`. The fake
filters on simple `key=value` pairs. The gateway applies the full label syntax
validation and authorization checks.

## Update

`Update` applies only the fields whose pointers or maps are non-nil. Use a
non-nil empty labels map to remove all labels. Set `ExpectedResourceVersion`
to a nonzero version for optimistic concurrency; zero skips the check.

```go
value := os.Getenv("NEW_API_KEY")
description := "rotated API key"
expectedVersion := secret.ResourceVersion

updated, err := client.Secrets().Update(ctx, "default", "provider-api-key", &v1.SecretUpdate{
    Value:                   &value,
    Description:             &description,
    Labels:                  map[string]string{"environment": "production"},
    ExpectedResourceVersion: expectedVersion,
    RequestID:               uuid.NewString(),
})
if err != nil {
    log.Fatal(err)
}
fmt.Printf("updated secret metadata to version %d\n", updated.ResourceVersion)
```

Do not log secret values or include them in error messages. A non-nil empty
`Value` is rejected by the server.

See also: [Error Handling](../error-handling.md), [Testing](../testing.md)
