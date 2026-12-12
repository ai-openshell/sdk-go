// SPDX-FileCopyrightText: Copyright (c) 2026 NVIDIA CORPORATION & AFFILIATES. All rights reserved.
// SPDX-License-Identifier: Apache-2.0

package converter

import (
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
)

// RootfsTarStagingFromProto converts a gateway-issued staging slot to its SDK type.
func RootfsTarStagingFromProto(resp *pb.BeginRootfsTarStagingResponse) *types.RootfsTarStaging {
	if resp == nil {
		return nil
	}
	return &types.RootfsTarStaging{
		StagingToken: resp.GetStagingToken(),
		UploadPath:   resp.GetUploadPath(),
		MaxBytes:     resp.GetMaxBytes(),
		ExpiresAt:    TimeFromProto(resp.GetExpirationTime()),
	}
}
