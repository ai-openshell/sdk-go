// SPDX-License-Identifier: Apache-2.0

package converter

import (
	"fmt"
	"strings"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
)

// enumLabel lowercases a proto enum name without its prefix. The zero value
// (UNSPECIFIED) maps to "".
func enumLabel(e fmt.Stringer, prefix string) string {
	label := strings.TrimPrefix(e.String(), prefix)
	if label == "UNSPECIFIED" {
		return ""
	}
	return strings.ToLower(label)
}

// ProviderReadinessStatusFromProto converts a proto ProviderReadinessStatus.
func ProviderReadinessStatusFromProto(s *pb.ProviderReadinessStatus) *types.ProviderReadinessStatus {
	if s == nil {
		return nil
	}
	return &types.ProviderReadinessStatus{
		Receipt:           providerMutationReceiptFromProto(s.GetReceipt()),
		State:             types.ProviderReadinessState(enumLabel(s.GetState(), "PROVIDER_READINESS_STATE_")),
		Reason:            providerReadinessReasonFromProto(s.GetReason()),
		Observed:          providerReadinessObservationFromProto(s.GetObserved()),
		NetworkInstanceID: s.GetNetworkInstanceId(),
		ObservedAt:        TimeFromProto(s.GetObservedTime()),
		EvaluatedAt:       TimeFromProto(s.GetEvaluatedTime()),
		Operation:         configUpdateOperationFromProto(s.GetOperation()),
	}
}

func providerReadinessReasonFromProto(r pb.ProviderReadinessReason) types.ProviderReadinessReason {
	return types.ProviderReadinessReason(enumLabel(r, "PROVIDER_READINESS_REASON_"))
}

func providerMutationReceiptFromProto(r *pb.ProviderMutationReceipt) *types.ProviderMutationReceipt {
	if r == nil {
		return nil
	}
	return &types.ProviderMutationReceipt{
		ReceiptID:   r.GetReceiptId(),
		MutationID:  r.GetMutationId(),
		Provider:    r.GetProvider(),
		Workspace:   r.GetWorkspace(),
		Kind:        types.ProviderMutationKind(enumLabel(r.GetKind(), "PROVIDER_MUTATION_KIND_")),
		Desired:     providerDesiredIdentityFromProto(r.GetDesired()),
		PersistedAt: TimeFromProto(r.GetPersistedTime()),
	}
}

func providerDesiredIdentityFromProto(d *pb.ProviderDesiredIdentity) *types.ProviderDesiredIdentity {
	if d == nil {
		return nil
	}
	return &types.ProviderDesiredIdentity{
		SandboxID:               d.GetSandboxId(),
		Sandbox:                 d.GetSandbox(),
		AttachmentEpoch:         d.GetAttachmentEpoch(),
		ProviderID:              d.GetProviderId(),
		ProviderResourceVersion: d.GetProviderResourceVersion(),
		ProviderEnvRevision:     d.GetProviderEnvRevision(),
		ConfigRevision:          d.GetConfigRevision(),
		PolicyHash:              d.GetPolicyHash(),
	}
}

func providerReadinessObservationFromProto(o *pb.ProviderReadinessObservation) *types.ProviderReadinessObservation {
	if o == nil {
		return nil
	}
	return &types.ProviderReadinessObservation{
		SessionID:                  o.GetSessionId(),
		Sequence:                   o.GetSequence(),
		AttachmentEpoch:            o.GetAttachmentEpoch(),
		ProviderEnvRevision:        o.GetProviderEnvRevision(),
		ConfigRevision:             o.GetConfigRevision(),
		PolicyHash:                 o.GetPolicyHash(),
		CredentialsInstalled:       o.GetCredentialsInstalled(),
		PolicyActive:               o.GetPolicyActive(),
		LaunchEnvironmentInstalled: o.GetLaunchEnvironmentInstalled(),
		ProcessInstanceID:          o.GetProcessInstanceId(),
		Reason:                     providerReadinessReasonFromProto(o.GetReason()),
	}
}

func configUpdateOperationFromProto(o *pb.ConfigUpdateOperation) *types.ConfigUpdateOperation {
	if o == nil {
		return nil
	}
	return &types.ConfigUpdateOperation{
		OperationID:    o.GetOperationId(),
		SandboxID:      o.GetSandboxId(),
		Component:      types.ConfigComponent(enumLabel(o.GetComponent(), "CONFIG_COMPONENT_")),
		State:          types.ConfigUpdateOperationState(enumLabel(o.GetState(), "CONFIG_UPDATE_OPERATION_STATE_")),
		Outcome:        types.ConfigApplyOutcome(enumLabel(o.GetOutcome(), "CONFIG_APPLY_OUTCOME_")),
		SanitizedError: o.GetSanitizedError(),
		CreatedAt:      TimeFromProto(o.GetCreatedTime()),
		UpdatedAt:      TimeFromProto(o.GetUpdatedTime()),
		CompletedAt:    TimeFromProto(o.GetCompletedTime()),
	}
}
