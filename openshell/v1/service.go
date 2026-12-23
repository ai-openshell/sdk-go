// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package v1

import (
	"context"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
)

// ServiceEndpoint represents an exposed HTTP service endpoint within a sandbox.
type ServiceEndpoint = types.ServiceEndpoint

// ServiceExposure describes a loopback HTTP service to expose during sandbox creation.
type ServiceExposure = types.ServiceExposure

// ServiceAuthorizationMode controls handling of an incoming application Authorization header.
type ServiceAuthorizationMode = types.ServiceAuthorizationMode

const (
	// ServiceAuthorizationModeStrip removes Authorization before proxying to the service.
	ServiceAuthorizationModeStrip = types.ServiceAuthorizationModeStrip
	// ServiceAuthorizationModeBearerPassthrough forwards one valid bearer credential unchanged.
	ServiceAuthorizationModeBearerPassthrough = types.ServiceAuthorizationModeBearerPassthrough
)

// ServiceBackendHTTPVersion is the HTTP version used on the loopback hop to a service.
type ServiceBackendHTTPVersion = types.ServiceBackendHTTPVersion

const (
	// ServiceBackendHTTPVersionHTTP1 connects to the service with cleartext HTTP/1.1.
	ServiceBackendHTTPVersionHTTP1 = types.ServiceBackendHTTPVersionHTTP1
	// ServiceBackendHTTPVersionHTTP2 connects to the service with cleartext HTTP/2 with prior knowledge.
	ServiceBackendHTTPVersionHTTP2 = types.ServiceBackendHTTPVersionHTTP2
)

// ExposeServiceOptions configures service exposure behavior.
type ExposeServiceOptions struct {
	AuthorizationMode ServiceAuthorizationMode
	// BackendHTTPVersion selects the HTTP version on the loopback hop. The
	// zero value leaves it to the gateway, which uses HTTP/1.1.
	BackendHTTPVersion ServiceBackendHTTPVersion
}

// ServiceInterface defines operations for managing sandbox service endpoints.
type ServiceInterface interface {
	Expose(ctx context.Context, workspace, sandboxName, serviceName string, targetPort uint32, domain bool, opts ...ExposeServiceOptions) (*ServiceEndpoint, error)
	Get(ctx context.Context, workspace, sandboxName, serviceName string) (*ServiceEndpoint, error)
	List(workspace, sandboxName string, opts ...ListOptions) (*Pager[*ServiceEndpoint], error)
	ListAll(ctx context.Context, workspace, sandboxName string, opts ...ListOptions) ([]*ServiceEndpoint, error)
	Delete(ctx context.Context, workspace, sandboxName, serviceName string, opts ...DeleteOptions) (*DeletionResult, error)
}
