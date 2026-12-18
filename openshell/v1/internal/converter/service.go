// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package converter

import (
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	dm "github.com/ai-openshell/sdk-go/proto/datamodelv1"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
)

// ServiceEndpointFromProto converts a proto ServiceEndpointResponse to an SDK ServiceEndpoint.
// The response flattens the nested Endpoint and top-level URL into a single SDK type.
func ServiceEndpointFromProto(resp *pb.ServiceEndpointResponse) *types.ServiceEndpoint {
	if resp == nil {
		return nil
	}

	result := &types.ServiceEndpoint{
		URL:            resp.GetUrl(),
		ApplicationURL: resp.GetApplicationUrl(),
		GatewayURL:     resp.GetGatewayUrl(),
	}

	if ep := resp.GetEndpoint(); ep != nil {
		result.SandboxID = ep.GetSandboxId()
		result.Sandbox = ep.GetSandbox()
		result.Name = ep.GetName()
		result.TargetPort = ep.GetTargetPort()
		result.Domain = ep.GetDomain()
		result.AuthorizationMode = serviceAuthorizationModeFromProto(ep.GetAuthorizationMode())
		result.BackendHTTPVersion = ServiceBackendHTTPVersionFromProto(ep.GetBackendHttpVersion())

		if m := ep.GetMetadata(); m != nil {
			result.ID = m.GetId()
			result.Workspace = m.GetWorkspace()
		}
	}

	return result
}

// ServiceEndpointToProto converts an SDK ServiceEndpoint to a proto ServiceEndpointResponse.
func ServiceEndpointToProto(se *types.ServiceEndpoint) *pb.ServiceEndpointResponse {
	if se == nil {
		return nil
	}

	return &pb.ServiceEndpointResponse{
		Endpoint: &pb.ServiceEndpoint{
			Metadata: &dm.ObjectMeta{
				Id:        se.ID,
				Workspace: se.Workspace,
			},
			SandboxId:          se.SandboxID,
			Sandbox:            se.Sandbox,
			Name:               se.Name,
			TargetPort:         se.TargetPort,
			Domain:             se.Domain,
			AuthorizationMode:  serviceAuthorizationModeToProto(se.AuthorizationMode),
			BackendHttpVersion: ServiceBackendHTTPVersionToProto(se.BackendHTTPVersion),
		},
		Url:            se.URL,
		ApplicationUrl: se.ApplicationURL,
		GatewayUrl:     se.GatewayURL,
	}
}

func serviceAuthorizationModeToProto(mode types.ServiceAuthorizationMode) pb.ServiceAuthorizationMode {
	if mode == types.ServiceAuthorizationModeBearerPassthrough {
		return pb.ServiceAuthorizationMode_SERVICE_AUTHORIZATION_MODE_BEARER_PASSTHROUGH
	}
	return pb.ServiceAuthorizationMode_SERVICE_AUTHORIZATION_MODE_STRIP
}

func serviceAuthorizationModeFromProto(mode pb.ServiceAuthorizationMode) types.ServiceAuthorizationMode {
	if mode == pb.ServiceAuthorizationMode_SERVICE_AUTHORIZATION_MODE_BEARER_PASSTHROUGH {
		return types.ServiceAuthorizationModeBearerPassthrough
	}
	return types.ServiceAuthorizationModeStrip
}

// ServiceBackendHTTPVersionToProto converts an SDK backend HTTP version to its
// proto enum. The zero value becomes UNSPECIFIED so the gateway applies its
// default.
func ServiceBackendHTTPVersionToProto(version types.ServiceBackendHTTPVersion) pb.ServiceBackendHttpVersion {
	return pb.ServiceBackendHttpVersion(version)
}

// ServiceBackendHTTPVersionFromProto converts a proto backend HTTP version to
// the SDK type. UNSPECIFIED resolves to HTTP/1.1, the version the gateway uses
// when none is set; values this SDK does not know pass through unchanged.
func ServiceBackendHTTPVersionFromProto(version pb.ServiceBackendHttpVersion) types.ServiceBackendHTTPVersion {
	if version == pb.ServiceBackendHttpVersion_SERVICE_BACKEND_HTTP_VERSION_UNSPECIFIED {
		return types.ServiceBackendHTTPVersionHTTP1
	}
	return types.ServiceBackendHTTPVersion(version)
}
