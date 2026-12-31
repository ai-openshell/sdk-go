// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/oauth2"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	v1 "github.com/ai-openshell/sdk-go/openshell/v1"
	"github.com/ai-openshell/sdk-go/openshell/v1/gateway"
	"github.com/ai-openshell/sdk-go/openshell/v1/internal/oidcclient"
)

type clientCredentialsFixture struct {
	Request struct {
		GrantType    string   `json:"grant_type"`
		ClientID     string   `json:"client_id"`
		ClientSecret string   `json:"client_secret"`
		Scopes       []string `json:"scopes"`
		Scope        string   `json:"scope"`
		Audience     string   `json:"audience"`
	} `json:"request"`
	Expiry struct {
		LeewaySeconds    int               `json:"leeway_seconds"`
		ValidExpiresIn   int64             `json:"valid_expires_in"`
		InvalidExpiresIn []json.RawMessage `json:"invalid_expires_in"`
	} `json:"expiry"`
	Discovery struct {
		ConfiguredIssuer string `json:"configured_issuer"`
		MatchingIssuer   string `json:"matching_issuer"`
		MismatchedIssuer string `json:"mismatched_issuer"`
		RedirectStatuses []int  `json:"redirect_statuses"`
	} `json:"discovery"`
	Limits struct {
		MaxResponseBytes int `json:"max_response_bytes"`
	} `json:"limits"`
	URLs struct {
		Allowed  []string `json:"allowed"`
		Rejected []string `json:"rejected"`
	} `json:"urls"`
}

func loadClientCredentialsFixture(t *testing.T) clientCredentialsFixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "oauth-client-credentials.json"))
	require.NoError(t, err)
	var fixture clientCredentialsFixture
	require.NoError(t, json.Unmarshal(data, &fixture))
	return fixture
}

func TestClientCredentialsConformanceFixture(t *testing.T) {
	fixture := loadClientCredentialsFixture(t)
	assert.Equal(t, int(clientCredentialsLeeway/time.Second), fixture.Expiry.LeewaySeconds)
	for _, raw := range fixture.URLs.Allowed {
		assert.NoError(t, oidcclient.ValidateSecureURL("issuer", raw), raw)
	}
	for _, raw := range fixture.URLs.Rejected {
		assert.Error(t, oidcclient.ValidateSecureURL("issuer", raw), raw)
	}
}

func TestClientCredentialsRejectsInvalidExpiryConformance(t *testing.T) {
	fixture := loadClientCredentialsFixture(t)
	for _, raw := range fixture.Expiry.InvalidExpiresIn {
		raw := raw
		t.Run(string(raw), func(t *testing.T) {
			oidcclient.ResetDiscoveryCache()
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/.well-known/openid-configuration" {
					_ = json.NewEncoder(w).Encode(map[string]string{
						"issuer":                 server.URL,
						"authorization_endpoint": server.URL + "/authorize",
						"token_endpoint":         server.URL + "/token",
					})
					return
				}
				_, _ = fmt.Fprintf(w, `{"access_token":"sensitive-access-token","expires_in":%s}`, raw)
			}))
			t.Cleanup(server.Close)

			_, err := ClientCredentials(
				context.Background(),
				WithIssuer(server.URL),
				WithClientID("client"),
				WithClientSecret("secret"),
			)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "sensitive-access-token")
		})
	}
}

func TestClientCredentialsMissingExpiryCompatibility(t *testing.T) {
	oidcclient.ResetDiscoveryCache()
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/openid-configuration" {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 server.URL,
				"authorization_endpoint": server.URL + "/authorize",
				"token_endpoint":         server.URL + "/token",
			})
			return
		}
		_, _ = w.Write([]byte(`{"access_token":"token","token_type":"Bearer"}`))
	}))
	t.Cleanup(server.Close)

	opts := []LoginOption{
		WithIssuer(server.URL),
		WithClientID("client"),
		WithClientSecret("secret"),
	}
	token, err := ClientCredentials(context.Background(), opts...)
	require.NoError(t, err)
	assert.True(t, token.Expiry.IsZero())

	auth, err := NewClientCredentialsAuth(opts...)
	require.NoError(t, err)
	metadata, err := auth.GetRequestMetadata(context.Background())
	require.Error(t, err)
	assert.Nil(t, metadata)
	assert.Contains(t, err.Error(), "positive expires_in")
}

func TestClientCredentialsRefusesRedirectsConformance(t *testing.T) {
	fixture := loadClientCredentialsFixture(t)
	for _, status := range fixture.Discovery.RedirectStatuses {
		status := status
		for _, endpoint := range []string{"discovery", "token"} {
			endpoint := endpoint
			t.Run(fmt.Sprintf("%s_%d", endpoint, status), func(t *testing.T) {
				oidcclient.ResetDiscoveryCache()
				var server *httptest.Server
				var redirected atomic.Bool
				server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					switch r.URL.Path {
					case "/.well-known/openid-configuration":
						if endpoint == "discovery" {
							w.Header().Set("Location", server.URL+"/redirected")
							w.WriteHeader(status)
							return
						}
						_ = json.NewEncoder(w).Encode(map[string]string{
							"issuer":                 server.URL,
							"authorization_endpoint": server.URL + "/authorize",
							"token_endpoint":         server.URL + "/token",
						})
					case "/token":
						w.Header().Set("Location", server.URL+"/redirected")
						w.WriteHeader(status)
					case "/redirected":
						redirected.Store(true)
					}
				}))
				t.Cleanup(server.Close)

				_, err := ClientCredentials(
					context.Background(),
					WithIssuer(server.URL),
					WithClientID("client"),
					WithClientSecret("secret"),
				)
				require.Error(t, err)
				assert.False(t, redirected.Load())
			})
		}
	}
}

func TestClientCredentialsRejectsMismatchedIssuerConformance(t *testing.T) {
	oidcclient.ResetDiscoveryCache()
	fixture := loadClientCredentialsFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]string{
			"issuer":                 fixture.Discovery.MismatchedIssuer,
			"authorization_endpoint": fixture.Discovery.MismatchedIssuer + "/authorize",
			"token_endpoint":         fixture.Discovery.MismatchedIssuer + "/token",
		})
	}))
	t.Cleanup(server.Close)

	_, err := ClientCredentials(
		context.Background(),
		WithIssuer(server.URL),
		WithClientID("client"),
		WithClientSecret("secret"),
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "issuer")
}

func TestClientCredentialsRejectsOversizedResponseConformance(t *testing.T) {
	oidcclient.ResetDiscoveryCache()
	fixture := loadClientCredentialsFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(make([]byte, fixture.Limits.MaxResponseBytes+1))
	}))
	t.Cleanup(server.Close)

	_, err := ClientCredentials(
		context.Background(),
		WithIssuer(server.URL),
		WithClientID("client"),
		WithClientSecret("secret"),
	)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "too large")
}

func TestClientCredentialsAuthSingleFlightRenewalAndFields(t *testing.T) {
	oidcclient.ResetDiscoveryCache()
	fixture := loadClientCredentialsFixture(t)
	var server *httptest.Server
	var calls atomic.Int32
	var formsMu sync.Mutex
	var forms []url.Values
	release := make(chan struct{})
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/openid-configuration" {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 server.URL,
				"authorization_endpoint": server.URL + "/authorize",
				"token_endpoint":         server.URL + "/token",
			})
			return
		}
		if calls.Add(1) == 1 {
			<-release
		}
		require.NoError(t, r.ParseForm())
		formsMu.Lock()
		forms = append(forms, r.Form)
		formsMu.Unlock()
		_, _ = w.Write([]byte(tokenResponseJSON("token", "", 3600)))
	}))
	t.Cleanup(server.Close)

	auth, err := NewClientCredentialsAuth(
		WithIssuer(server.URL),
		WithClientID(fixture.Request.ClientID),
		WithClientSecret(fixture.Request.ClientSecret),
		WithScopes(fixture.Request.Scopes...),
		WithAudience(fixture.Request.Audience),
	)
	require.NoError(t, err)
	assert.NotContains(t, fmt.Sprintf("%#v", auth), "secret")

	results := make(chan error, 12)
	for range 12 {
		go func() {
			metadata, callErr := auth.GetRequestMetadata(context.Background())
			if callErr == nil && metadata["authorization"] != "Bearer token" {
				callErr = errors.New("unexpected authorization metadata")
			}
			results <- callErr
		}()
	}
	require.Eventually(t, func() bool { return calls.Load() == 1 }, time.Second, time.Millisecond)
	close(release)
	for range 12 {
		require.NoError(t, <-results)
	}
	assert.Equal(t, int32(1), calls.Load())
	require.Len(t, forms, 1)
	assert.Equal(t, fixture.Request.GrantType, forms[0].Get("grant_type"))
	assert.Equal(t, fixture.Request.ClientID, forms[0].Get("client_id"))
	assert.Equal(t, fixture.Request.ClientSecret, forms[0].Get("client_secret"))
	assert.Equal(t, fixture.Request.Scope, forms[0].Get("scope"))
	assert.Equal(t, fixture.Request.Audience, forms[0].Get("audience"))

	concrete := auth.(*clientCredentialsAuth)
	concrete.mu.Lock()
	concrete.token.Expiry = time.Now()
	concrete.mu.Unlock()
	_, err = auth.GetRequestMetadata(context.Background())
	require.NoError(t, err)
	assert.Equal(t, int32(2), calls.Load())
}

func TestClientCredentialsAuthLateFlightReusesCachedToken(t *testing.T) {
	auth := &clientCredentialsAuth{
		token: &oauth2.Token{
			AccessToken: "cached-token",
			Expiry:      time.Now().Add(time.Hour),
		},
	}

	accessToken, err := auth.accessTokenForExchange()
	require.NoError(t, err)
	assert.Equal(t, "cached-token", accessToken)
}

// No caller can cancel the detached background exchange, so a non-positive
// timeout falls back to the default instead of leaving it unbounded. The
// exchange context must not be born expired either, so the exchange succeeds.
func TestClientCredentialsAuthNonPositiveTimeoutUsesDefaultBound(t *testing.T) {
	for _, timeout := range []time.Duration{0, -1 * time.Second} {
		t.Run(timeout.String(), func(t *testing.T) {
			oidcclient.ResetDiscoveryCache()
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/.well-known/openid-configuration" {
					_ = json.NewEncoder(w).Encode(map[string]string{
						"issuer":                 server.URL,
						"authorization_endpoint": server.URL + "/authorize",
						"token_endpoint":         server.URL + "/token",
					})
					return
				}
				_, _ = w.Write([]byte(tokenResponseJSON("token", "", 3600)))
			}))
			t.Cleanup(server.Close)

			// The secret provider runs on the exchange context, so it sees
			// the bound the exchange runs under.
			var remaining time.Duration
			var hasDeadline bool
			auth, err := NewClientCredentialsAuth(
				WithIssuer(server.URL),
				WithClientID("client"),
				WithClientSecretProvider(func(ctx context.Context) (string, error) {
					var deadline time.Time
					deadline, hasDeadline = ctx.Deadline()
					remaining = time.Until(deadline)
					return "secret", nil
				}),
				WithTimeout(timeout),
			)
			require.NoError(t, err)

			metadata, err := auth.GetRequestMetadata(context.Background())
			require.NoError(t, err)
			assert.Equal(t, "Bearer token", metadata["authorization"])
			require.True(t, hasDeadline, "the background exchange must have a deadline")
			assert.Greater(t, remaining, defaultTimeout-time.Minute)
			assert.LessOrEqual(t, remaining, defaultTimeout)
		})
	}
}

// The client credentials grant has no user and no ID token, so "openid" must
// never be forced onto it the way the interactive flows force it.
func TestClientCredentialsScopesAreNotNormalized(t *testing.T) {
	tests := []struct {
		name string
		opts []LoginOption
		want []string
	}{
		{
			name: "unset sends no scopes",
			opts: nil,
			want: nil,
		},
		{
			name: "explicit empty sends no scopes",
			opts: []LoginOption{WithScopes()},
			want: []string{},
		},
		{
			name: "application scopes are sent verbatim",
			opts: []LoginOption{WithScopes("sandbox:read", "sandbox:write")},
			want: []string{"sandbox:read", "sandbox:write"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			opts := append([]LoginOption{
				WithIssuer("https://issuer.example.com"),
				WithClientID("client"),
				WithClientSecret("secret"),
			}, tt.opts...)

			cfg, err := resolveClientCredentialsConfig(opts...)
			require.NoError(t, err)
			assert.Equal(t, tt.want, cfg.scopes)
		})
	}
}

// Without scopes (unset or WithScopes()), the token request must carry no
// scope parameter at all, not a bare "scope=", for both entry points.
func TestClientCredentialsSendNoScopeParameterWithoutScopes(t *testing.T) {
	entryPoints := map[string]func(opts ...LoginOption) error{
		"ClientCredentials": func(opts ...LoginOption) error {
			_, err := ClientCredentials(context.Background(), opts...)
			return err
		},
		"NewClientCredentialsAuth": func(opts ...LoginOption) error {
			auth, err := NewClientCredentialsAuth(opts...)
			if err != nil {
				return err
			}
			_, err = auth.GetRequestMetadata(context.Background())
			return err
		},
	}
	scopeOptions := map[string][]LoginOption{
		"unset":          nil,
		"explicit empty": {WithScopes()},
	}

	for entryName, run := range entryPoints {
		for scopeName, scopeOpts := range scopeOptions {
			t.Run(entryName+"/"+scopeName, func(t *testing.T) {
				oidcclient.ResetDiscoveryCache()
				var form url.Values
				var srv *httptest.Server
				srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/.well-known/openid-configuration" {
						_ = json.NewEncoder(w).Encode(map[string]string{
							"issuer":                 srv.URL,
							"authorization_endpoint": srv.URL + "/authorize",
							"token_endpoint":         srv.URL + "/token",
						})
						return
					}
					_ = r.ParseForm()
					form = r.Form
					_, _ = w.Write([]byte(tokenResponseJSON("token", "", 3600)))
				}))
				t.Cleanup(srv.Close)

				opts := append([]LoginOption{
					WithIssuer(srv.URL),
					WithClientID("client"),
					WithClientSecret("secret"),
				}, scopeOpts...)
				require.NoError(t, run(opts...))
				require.NotNil(t, form, "the token request was never made")
				assert.False(t, form.Has("scope"), "unexpected scope parameter %q", form.Get("scope"))
			})
		}
	}
}

// ClientCredentials applies WithTimeout when the caller's context has no
// deadline, the same way Login and DeviceLogin do.
func TestClientCredentials_WithTimeoutBoundsExchange(t *testing.T) {
	start := time.Now()
	_, err := ClientCredentials(context.Background(),
		WithIssuer("https://issuer.example.com"),
		WithClientID("client"),
		WithClientSecretProvider(func(ctx context.Context) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		}),
		WithTimeout(50*time.Millisecond),
	)
	require.ErrorIs(t, err, ErrClientCredentials)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Less(t, time.Since(start), 5*time.Second)
}

// A token endpoint that outlives the deadline yields an error that matches
// context.DeadlineExceeded, so callers can tell a timeout from a provider
// failure.
func TestClientCredentials_TokenRequestTimeoutWrapsContextError(t *testing.T) {
	oidcclient.ResetDiscoveryCache()
	release := make(chan struct{})
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/openid-configuration" {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 srv.URL,
				"authorization_endpoint": srv.URL + "/authorize",
				"token_endpoint":         srv.URL + "/token",
			})
			return
		}
		// Hold the token response until the test ends.
		<-release
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() { close(release) }) // runs before srv.Close

	// Fetch discovery first, so the timeout hits the token request.
	_, err := oidcclient.Discover(context.Background(), srv.URL)
	require.NoError(t, err)

	_, err = ClientCredentials(context.Background(),
		WithIssuer(srv.URL),
		WithClientID("client"),
		WithClientSecret("secret"),
		WithTimeout(50*time.Millisecond),
	)
	require.ErrorIs(t, err, ErrClientCredentials)
	assert.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Contains(t, err.Error(), "token request failed")
}

// The other two WithTimeout rules for ClientCredentials: a caller deadline
// wins over WithTimeout, and a non-positive timeout means no deadline.
func TestClientCredentials_TimeoutDeadlineRules(t *testing.T) {
	callerDeadline := time.Now().Add(time.Hour)
	tests := []struct {
		name         string
		ctxDeadline  bool
		timeout      time.Duration
		wantDeadline bool
	}{
		{name: "caller deadline wins", ctxDeadline: true, timeout: time.Second, wantDeadline: true},
		{name: "zero timeout", timeout: 0},
		{name: "negative timeout", timeout: -time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oidcclient.ResetDiscoveryCache()
			provider := setupCredentialsMockProvider(t, "client", "secret")

			ctx := context.Background()
			if tt.ctxDeadline {
				var cancel context.CancelFunc
				ctx, cancel = context.WithDeadline(ctx, callerDeadline)
				t.Cleanup(cancel)
			}

			// The secret provider runs on the exchange context, so it sees
			// the deadline the exchange runs under.
			var deadline time.Time
			var hasDeadline bool
			_, err := ClientCredentials(ctx,
				WithIssuer(provider.URL),
				WithClientID("client"),
				WithClientSecretProvider(func(ctx context.Context) (string, error) {
					deadline, hasDeadline = ctx.Deadline()
					return "secret", nil
				}),
				WithTimeout(tt.timeout),
			)
			require.NoError(t, err)
			require.Equal(t, tt.wantDeadline, hasDeadline)
			if tt.wantDeadline {
				assert.True(t, deadline.Equal(callerDeadline), "deadline %v, want the caller's %v", deadline, callerDeadline)
			}
		})
	}
}

func TestClientCredentialsAuthCancellationDoesNotPoisonSharedExchange(t *testing.T) {
	oidcclient.ResetDiscoveryCache()
	var server *httptest.Server
	started := make(chan struct{})
	release := make(chan struct{})
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/openid-configuration" {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 server.URL,
				"authorization_endpoint": server.URL + "/authorize",
				"token_endpoint":         server.URL + "/token",
			})
			return
		}
		close(started)
		<-release
		_, _ = w.Write([]byte(tokenResponseJSON("token", "", 3600)))
	}))
	t.Cleanup(server.Close)
	auth, err := NewClientCredentialsAuth(
		WithIssuer(server.URL), WithClientID("client"), WithClientSecret("secret"),
	)
	require.NoError(t, err)

	canceled, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, callErr := auth.GetRequestMetadata(canceled)
		first <- callErr
	}()
	<-started
	second := make(chan error, 1)
	go func() {
		_, callErr := auth.GetRequestMetadata(context.Background())
		second <- callErr
	}()
	cancel()
	assert.ErrorIs(t, <-first, context.Canceled)
	close(release)
	require.NoError(t, <-second)
}

// TestClientCredentialsAuthEndedWaitIsNotUnauthenticated checks that an RPC
// whose context ends while it waits for a slow provider fails with the
// context's status, so callers do not mistake it for a rejected login.
func TestClientCredentialsAuthEndedWaitIsNotUnauthenticated(t *testing.T) {
	tests := []struct {
		name string
		end  func(ctx context.Context, waiting <-chan struct{}) (context.Context, context.CancelFunc)
		is   func(error) bool
	}{
		{
			name: "deadline",
			end: func(ctx context.Context, _ <-chan struct{}) (context.Context, context.CancelFunc) {
				return context.WithTimeout(ctx, 500*time.Millisecond)
			},
			is: v1.IsDeadlineExceeded,
		},
		{
			name: "cancel",
			end: func(ctx context.Context, waiting <-chan struct{}) (context.Context, context.CancelFunc) {
				ctx, cancel := context.WithCancel(ctx)
				go func() {
					<-waiting
					cancel()
				}()
				return ctx, cancel
			},
			is: v1.IsCancelled,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			oidcclient.ResetDiscoveryCache()
			waiting := make(chan struct{})
			release := make(chan struct{})
			var once sync.Once
			issuer := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				once.Do(func() { close(waiting) })
				<-release
			}))
			t.Cleanup(issuer.Close)
			t.Cleanup(func() { close(release) })

			// Borrow httptest's self-signed certificate for the gRPC listener.
			certSrv := httptest.NewTLSServer(http.NotFoundHandler())
			cert := certSrv.TLS.Certificates[0]
			certSrv.Close()
			lis, err := net.Listen("tcp", "127.0.0.1:0")
			require.NoError(t, err)
			srv := grpc.NewServer(grpc.Creds(credentials.NewServerTLSFromCert(&cert)))
			go func() { _ = srv.Serve(lis) }()
			t.Cleanup(srv.Stop)

			auth, err := NewClientCredentialsAuth(
				WithIssuer(issuer.URL), WithClientID("client"), WithClientSecret("secret"),
			)
			require.NoError(t, err)
			client, err := v1.NewClient(v1.Config{
				Address: lis.Addr().String(),
				TLS:     &v1.TLSConfig{Insecure: true},
				Auth:    auth,
			})
			require.NoError(t, err)
			t.Cleanup(func() { _ = client.Close() })

			ctx, cancel := tt.end(context.Background(), waiting)
			defer cancel()
			_, err = client.Health().Check(ctx)
			require.Error(t, err)
			assert.True(t, tt.is(err), "got %v", err)
			assert.False(t, v1.IsUnauthenticated(err), "got %v", err)
		})
	}
}

func TestClientCredentialsAuthRedactsSecretProviderError(t *testing.T) {
	auth, err := NewClientCredentialsAuth(
		WithIssuer("http://localhost:8080"),
		WithClientID("client"),
		WithClientSecretProvider(func(context.Context) (string, error) {
			return "", errors.New("supplier-sensitive-detail")
		}),
	)
	require.NoError(t, err)
	_, err = auth.GetRequestMetadata(context.Background())
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "supplier-sensitive-detail")
}

func TestClientCredentialsAuthFailsClosedOnRenewalError(t *testing.T) {
	oidcclient.ResetDiscoveryCache()
	var server *httptest.Server
	var fail atomic.Bool
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/.well-known/openid-configuration" {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"issuer":                 server.URL,
				"authorization_endpoint": server.URL + "/authorize",
				"token_endpoint":         server.URL + "/token",
			})
			return
		}
		if fail.Load() {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":"provider-sensitive-detail"}`))
			return
		}
		_, _ = w.Write([]byte(tokenResponseJSON("stale", "", 3600)))
	}))
	t.Cleanup(server.Close)
	auth, err := NewClientCredentialsAuth(
		WithIssuer(server.URL), WithClientID("client"), WithClientSecret("secret"),
	)
	require.NoError(t, err)
	_, err = auth.GetRequestMetadata(context.Background())
	require.NoError(t, err)
	concrete := auth.(*clientCredentialsAuth)
	concrete.mu.Lock()
	concrete.token.Expiry = time.Now()
	concrete.mu.Unlock()
	fail.Store(true)
	metadata, err := auth.GetRequestMetadata(context.Background())
	require.Error(t, err)
	assert.Nil(t, metadata)
	assert.NotContains(t, err.Error(), "stale")
	assert.NotContains(t, err.Error(), "provider-sensitive-detail")
}

// --- T023: Client credentials tests ---

// setupCredentialsMockProvider creates a mock OIDC provider for client
// credentials testing. The token endpoint validates Basic Auth and
// returns a token response. Returns the server and the expected
// client ID / client secret pair.
func setupCredentialsMockProvider(t *testing.T, expectedClientID, expectedSecret string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server

	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		doc := map[string]any{
			"issuer":                 srv.URL,
			"authorization_endpoint": srv.URL + "/authorize",
			"token_endpoint":         srv.URL + "/token",
		}
		_ = json.NewEncoder(w).Encode(doc)
	})

	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()

		// Validate grant type.
		if r.Form.Get("grant_type") != "client_credentials" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"unsupported_grant_type","error_description":"expected client_credentials"}`))
			return
		}

		// Check credentials from form body (client_id + client_secret)
		// or Basic Auth header.
		clientID := r.Form.Get("client_id")
		clientSecret := r.Form.Get("client_secret")
		if clientID == "" || clientSecret == "" {
			// Try Basic Auth.
			var ok bool
			clientID, clientSecret, ok = r.BasicAuth()
			if !ok {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"invalid_client","error_description":"missing credentials"}`))
				return
			}
		}

		if clientID != expectedClientID || clientSecret != expectedSecret {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"invalid_client","error_description":"invalid credentials"}`))
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(tokenResponseJSON("cc-access-token", "", 3600)))
	})

	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// TestClientCredentials_Success verifies the happy path: valid client
// ID, secret, and issuer produce a valid access token.
func TestClientCredentials_Success(t *testing.T) {
	oidcclient.ResetDiscoveryCache()

	provider := setupCredentialsMockProvider(t, "my-client", "my-secret")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tok, err := ClientCredentials(ctx,
		WithIssuer(provider.URL),
		WithClientID("my-client"),
		WithClientSecret("my-secret"),
	)
	require.NoError(t, err)
	assert.Equal(t, "cc-access-token", tok.AccessToken)
	assert.Empty(t, tok.RefreshToken, "client credentials should not return a refresh token")
}

// TestClientCredentials_MissingIssuer verifies that ClientCredentials
// returns ErrOIDCConfig when the issuer is not set.
func TestClientCredentials_MissingIssuer(t *testing.T) {
	oidcclient.ResetDiscoveryCache()

	_, err := ClientCredentials(context.Background(),
		WithClientID("my-client"),
		WithClientSecret("my-secret"),
	)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrOIDCConfig), "expected ErrOIDCConfig, got: %v", err)
}

// TestClientCredentials_MissingClientID verifies that ClientCredentials
// returns ErrOIDCConfig when the client ID is not set.
func TestClientCredentials_MissingClientID(t *testing.T) {
	oidcclient.ResetDiscoveryCache()

	_, err := ClientCredentials(context.Background(),
		WithIssuer("https://example.com"),
		WithClientSecret("my-secret"),
	)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrOIDCConfig), "expected ErrOIDCConfig, got: %v", err)
}

// TestClientCredentials_MissingClientSecret verifies that
// ClientCredentials returns ErrClientCredentials when the secret is
// missing.
func TestClientCredentials_MissingClientSecret(t *testing.T) {
	oidcclient.ResetDiscoveryCache()

	_, err := ClientCredentials(context.Background(),
		WithIssuer("https://example.com"),
		WithClientID("my-client"),
	)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrClientCredentials), "expected ErrClientCredentials, got: %v", err)
}

// TestClientCredentials_InvalidCredentials verifies that
// ClientCredentials returns ErrClientCredentials when the provider
// rejects the credentials, and that the secret is not leaked in the
// error message.
func TestClientCredentials_InvalidCredentials(t *testing.T) {
	oidcclient.ResetDiscoveryCache()

	provider := setupCredentialsMockProvider(t, "good-client", "good-secret")

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	_, err := ClientCredentials(ctx,
		WithIssuer(provider.URL),
		WithClientID("good-client"),
		WithClientSecret("wrong-secret"),
	)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrClientCredentials), "expected ErrClientCredentials, got: %v", err)

	// FR-014: The secret must NEVER appear in error messages.
	assert.NotContains(t, err.Error(), "wrong-secret", "secret must not leak in error message")
	assert.NotContains(t, err.Error(), "good-secret", "secret must not leak in error message")
}

// TestClientCredentials_DiscoveryFailure verifies that
// ClientCredentials returns ErrDiscovery when the provider is
// unreachable.
func TestClientCredentials_DiscoveryFailure(t *testing.T) {
	oidcclient.ResetDiscoveryCache()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	_, err := ClientCredentials(ctx,
		WithIssuer("http://127.0.0.1:1"),
		WithClientID("my-client"),
		WithClientSecret("my-secret"),
	)
	require.Error(t, err)
	assert.True(t, errors.Is(err, ErrDiscovery), "expected ErrDiscovery, got: %v", err)
}

// TestClientCredentials_WithGateway verifies that ClientCredentials
// resolves OIDC config from gateway metadata when WithGateway is set.
func TestClientCredentials_WithGateway(t *testing.T) {
	oidcclient.ResetDiscoveryCache()

	provider := setupCredentialsMockProvider(t, "gw-client", "gw-secret")

	fakeConfig := &gateway.Config{
		Name:         "cc-gateway",
		Endpoint:     "gateway.example.com:443",
		Dir:          t.TempDir(),
		OIDCIssuer:   provider.URL,
		OIDCClientID: "gw-client",
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tok, err := ClientCredentials(ctx,
		WithGateway("cc-gateway"),
		WithClientSecret("gw-secret"),
		withGatewayResolver(func(name string) (*gateway.Config, error) {
			assert.Equal(t, "cc-gateway", name)
			return fakeConfig, nil
		}),
	)
	require.NoError(t, err)
	assert.Equal(t, "cc-access-token", tok.AccessToken)
}

// TestClientCredentials_CustomScopes verifies that WithScopes overrides
// default scopes in the client credentials request.
func TestClientCredentials_CustomScopes(t *testing.T) {
	oidcclient.ResetDiscoveryCache()

	var receivedScope string
	mux := http.NewServeMux()
	var srv *httptest.Server

	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		doc := map[string]any{
			"issuer":                 srv.URL,
			"authorization_endpoint": srv.URL + "/authorize",
			"token_endpoint":         srv.URL + "/token",
		}
		_ = json.NewEncoder(w).Encode(doc)
	})

	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		receivedScope = r.Form.Get("scope")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(tokenResponseJSON("scoped-cc-token", "", 3600)))
	})

	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	tok, err := ClientCredentials(ctx,
		WithIssuer(srv.URL),
		WithClientID("my-client"),
		WithClientSecret("my-secret"),
		WithScopes("api:read", "api:write"),
	)
	require.NoError(t, err)
	assert.Equal(t, "scoped-cc-token", tok.AccessToken)
	assert.Equal(t, "api:read api:write", receivedScope)
}

// TestClientCredentials_ContextCancellation verifies that
// ClientCredentials respects context cancellation.
func TestClientCredentials_ContextCancellation(t *testing.T) {
	oidcclient.ResetDiscoveryCache()

	provider := setupCredentialsMockProvider(t, "my-client", "my-secret")

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	_, err := ClientCredentials(ctx,
		WithIssuer(provider.URL),
		WithClientID("my-client"),
		WithClientSecret("my-secret"),
	)
	require.Error(t, err)
}
