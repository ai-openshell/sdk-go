// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package types

// ServiceAuthorizationMode controls handling of an incoming application Authorization header.
type ServiceAuthorizationMode int32

const (
	// ServiceAuthorizationModeStrip removes Authorization before proxying to the sandbox service.
	ServiceAuthorizationModeStrip ServiceAuthorizationMode = 1
	// ServiceAuthorizationModeBearerPassthrough forwards one valid bearer credential unchanged.
	ServiceAuthorizationModeBearerPassthrough ServiceAuthorizationMode = 2
)

// ServiceBackendHTTPVersion is the HTTP version the supervisor uses on the
// loopback hop to a sandbox service. The zero value leaves the choice to the
// gateway, which uses HTTP/1.1.
type ServiceBackendHTTPVersion int32

const (
	// ServiceBackendHTTPVersionHTTP1 connects to the service with cleartext HTTP/1.1.
	ServiceBackendHTTPVersionHTTP1 ServiceBackendHTTPVersion = 1
	// ServiceBackendHTTPVersionHTTP2 connects to the service with cleartext
	// HTTP/2 with prior knowledge, for backends such as gRPC servers.
	ServiceBackendHTTPVersionHTTP2 ServiceBackendHTTPVersion = 2
)

// ServiceExposure describes a loopback HTTP service to expose during sandbox creation.
type ServiceExposure struct {
	Service           string
	TargetPort        uint32
	AuthorizationMode ServiceAuthorizationMode
}

// ServiceEndpoint represents an exposed HTTP service on a sandbox.
type ServiceEndpoint struct {
	ID         string
	SandboxID  string
	Sandbox    string
	Name       string
	TargetPort uint32
	Domain     bool
	// URL is the preferred address: ApplicationURL when one is configured,
	// otherwise GatewayURL. A configured address does not mean the service is
	// ready.
	URL string
	// ApplicationURL is the configured public application address. Keep its
	// port as given. Empty when the gateway has no application ingress.
	ApplicationURL string
	// GatewayURL is the gateway-routed address, available alongside any
	// application ingress.
	GatewayURL        string
	Workspace         string
	AuthorizationMode ServiceAuthorizationMode
	// BackendHTTPVersion is the HTTP version used on the loopback hop to the
	// service. Endpoints read from the gateway report HTTP/1.1 when the
	// gateway leaves it unset.
	BackendHTTPVersion ServiceBackendHTTPVersion
}
