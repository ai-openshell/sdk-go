// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package converter

import (
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
)

// SandboxUpdateToProto converts a sandbox update, preserving field presence.
func SandboxUpdateToProto(update types.SandboxUpdate) *pb.UpdateSandboxRequest {
	req := &pb.UpdateSandboxRequest{
		ExpectedResourceVersion: update.ExpectedResourceVersion,
		RequestId:               update.RequestID,
		Environment:             sandboxMapUpdateToProto(update.Environment),
		Labels:                  sandboxMapUpdateToProto(update.Labels),
		Annotations:             sandboxMapUpdateToProto(update.Annotations),
	}
	if update.Image != nil {
		image := *update.Image
		req.Image = &image
	}
	if update.Command != nil {
		req.Command = &pb.SandboxCommandUpdate{Argv: CopyStringSlice(update.Command)}
	}
	return req
}

func sandboxMapUpdateToProto(values map[string]string) *pb.SandboxMapUpdate {
	if values == nil {
		return nil
	}
	return &pb.SandboxMapUpdate{Values: CopyStringMap(values)}
}
