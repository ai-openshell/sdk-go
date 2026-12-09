# Secrets

Accessor: `client.Secrets()` on `*v1.Client` and `*fake.Client`.

Use `List` to page through secret metadata in a named workspace. The gateway
requires a bearer token with the `secret:read` scope and at least the workspace
`user` role. Results include metadata such as name, labels, and when the value
was last written. Secret values are never returned.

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
