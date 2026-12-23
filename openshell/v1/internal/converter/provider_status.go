// SPDX-License-Identifier: Apache-2.0

package converter

import (
	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
)

// ProviderReadinessStatusFromProto converts a proto ProviderReadinessStatus.
func ProviderReadinessStatusFromProto(s *pb.ProviderReadinessStatus) *types.ProviderReadinessStatus {
	if s == nil {
		return nil
	}
	return &types.ProviderReadinessStatus{
		Receipt:           providerMutationReceiptFromProto(s.GetReceipt()),
		State:             providerReadinessStateFromProto(s.GetState()),
		Reason:            providerReadinessReasonFromProto(s.GetReason()),
		Observed:          providerReadinessObservationFromProto(s.GetObserved()),
		NetworkInstanceID: s.GetNetworkInstanceId(),
		ObservedAt:        TimeFromProto(s.GetObservedTime()),
		EvaluatedAt:       TimeFromProto(s.GetEvaluatedTime()),
		Operation:         configUpdateOperationFromProto(s.GetOperation()),
	}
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
		Kind:        providerMutationKindFromProto(r.GetKind()),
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
		Component:      configComponentFromProto(o.GetComponent()),
		TargetRevision: configSnapshotRevisionFromProto(o.GetTargetRevision()),
		State:          configUpdateOperationStateFromProto(o.GetState()),
		Outcome:        configApplyOutcomeFromProto(o.GetOutcome()),
		SanitizedError: o.GetSanitizedError(),
		CreatedAt:      TimeFromProto(o.GetCreatedTime()),
		UpdatedAt:      TimeFromProto(o.GetUpdatedTime()),
		CompletedAt:    TimeFromProto(o.GetCompletedTime()),
	}
}

func configSnapshotRevisionFromProto(r *pb.ConfigSnapshotRevision) *types.ConfigSnapshotRevision {
	if r == nil {
		return nil
	}
	out := &types.ConfigSnapshotRevision{}
	switch c := r.GetComponent().(type) {
	case *pb.ConfigSnapshotRevision_SandboxConfig:
		out.SandboxConfig = &types.SandboxConfigRevision{
			ConfigRevision:      c.SandboxConfig.GetConfigRevision(),
			PolicyVersion:       c.SandboxConfig.GetPolicyVersion(),
			PolicySource:        PolicySourceFromProto(c.SandboxConfig.GetPolicySource()),
			GlobalPolicyVersion: c.SandboxConfig.GetGlobalPolicyVersion(),
			SettingsRevision:    c.SandboxConfig.GetSettingsRevision(),
		}
	case *pb.ConfigSnapshotRevision_ProviderEnvironment:
		revision := c.ProviderEnvironment
		out.ProviderEnvironment = &revision
	case *pb.ConfigSnapshotRevision_ProviderTarget:
		out.ProviderTarget = providerDesiredIdentityFromProto(c.ProviderTarget)
	}
	return out
}

func providerMutationKindFromProto(v pb.ProviderMutationKind) types.ProviderMutationKind {
	switch v {
	case pb.ProviderMutationKind_PROVIDER_MUTATION_KIND_UNSPECIFIED:
		return ""
	case pb.ProviderMutationKind_PROVIDER_MUTATION_KIND_ATTACH:
		return types.ProviderMutationKindAttach
	case pb.ProviderMutationKind_PROVIDER_MUTATION_KIND_DETACH:
		return types.ProviderMutationKindDetach
	case pb.ProviderMutationKind_PROVIDER_MUTATION_KIND_UPDATE:
		return types.ProviderMutationKindUpdate
	case pb.ProviderMutationKind_PROVIDER_MUTATION_KIND_OBSERVE:
		return types.ProviderMutationKindObserve
	default:
		return types.ProviderMutationKindUnknown
	}
}

func providerReadinessStateFromProto(v pb.ProviderReadinessState) types.ProviderReadinessState {
	switch v {
	case pb.ProviderReadinessState_PROVIDER_READINESS_STATE_UNSPECIFIED:
		return ""
	case pb.ProviderReadinessState_PROVIDER_READINESS_STATE_PERSISTED:
		return types.ProviderReadinessStatePersisted
	case pb.ProviderReadinessState_PROVIDER_READINESS_STATE_PENDING:
		return types.ProviderReadinessStatePending
	case pb.ProviderReadinessState_PROVIDER_READINESS_STATE_READY:
		return types.ProviderReadinessStateReady
	case pb.ProviderReadinessState_PROVIDER_READINESS_STATE_WITHHELD:
		return types.ProviderReadinessStateWithheld
	case pb.ProviderReadinessState_PROVIDER_READINESS_STATE_REVOKED:
		return types.ProviderReadinessStateRevoked
	case pb.ProviderReadinessState_PROVIDER_READINESS_STATE_FAILED:
		return types.ProviderReadinessStateFailed
	case pb.ProviderReadinessState_PROVIDER_READINESS_STATE_SUPERSEDED:
		return types.ProviderReadinessStateSuperseded
	default:
		return types.ProviderReadinessStateUnknown
	}
}

func providerReadinessReasonFromProto(v pb.ProviderReadinessReason) types.ProviderReadinessReason {
	switch v {
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_UNSPECIFIED:
		return ""
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_WAITING_FOR_SUPERVISOR:
		return types.ProviderReadinessReasonWaitingForSupervisor
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_WAITING_FOR_CREDENTIALS:
		return types.ProviderReadinessReasonWaitingForCredentials
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_WAITING_FOR_POLICY:
		return types.ProviderReadinessReasonWaitingForPolicy
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_WAITING_FOR_PROCESS:
		return types.ProviderReadinessReasonWaitingForProcess
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_UNSUPPORTED_SUPERVISOR:
		return types.ProviderReadinessReasonUnsupportedSupervisor
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_CREDENTIALS_WITHHELD:
		return types.ProviderReadinessReasonCredentialsWithheld
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_CREDENTIAL_INSTALL_FAILED:
		return types.ProviderReadinessReasonCredentialInstallFailed
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_POLICY_ACTIVATION_FAILED:
		return types.ProviderReadinessReasonPolicyActivationFailed
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_PROCESS_INSTALL_FAILED:
		return types.ProviderReadinessReasonProcessInstallFailed
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_SUPERVISOR_DISCONNECTED:
		return types.ProviderReadinessReasonSupervisorDisconnected
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_SUPERVISOR_LEASE_EXPIRED:
		return types.ProviderReadinessReasonSupervisorLeaseExpired
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_DESIRED_STATE_CHANGED:
		return types.ProviderReadinessReasonDesiredStateChanged
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_CREDENTIAL_EXPIRED:
		return types.ProviderReadinessReasonCredentialExpired
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_LOCAL_POLICY:
		return types.ProviderReadinessReasonLocalPolicy
	case pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_SNAPSHOT_MISMATCH:
		return types.ProviderReadinessReasonSnapshotMismatch
	default:
		return types.ProviderReadinessReasonUnknown
	}
}

func configComponentFromProto(v pb.ConfigComponent) types.ConfigComponent {
	switch v {
	case pb.ConfigComponent_CONFIG_COMPONENT_UNSPECIFIED:
		return ""
	case pb.ConfigComponent_CONFIG_COMPONENT_SANDBOX_CONFIG:
		return types.ConfigComponentSandboxConfig
	case pb.ConfigComponent_CONFIG_COMPONENT_PROVIDER_ENVIRONMENT:
		return types.ConfigComponentProviderEnvironment
	default:
		return types.ConfigComponentUnknown
	}
}

func configUpdateOperationStateFromProto(v pb.ConfigUpdateOperationState) types.ConfigUpdateOperationState {
	switch v {
	case pb.ConfigUpdateOperationState_CONFIG_UPDATE_OPERATION_STATE_UNSPECIFIED:
		return ""
	case pb.ConfigUpdateOperationState_CONFIG_UPDATE_OPERATION_STATE_PENDING:
		return types.ConfigUpdateOperationStatePending
	case pb.ConfigUpdateOperationState_CONFIG_UPDATE_OPERATION_STATE_APPLIED:
		return types.ConfigUpdateOperationStateApplied
	case pb.ConfigUpdateOperationState_CONFIG_UPDATE_OPERATION_STATE_INACTIVE:
		return types.ConfigUpdateOperationStateInactive
	case pb.ConfigUpdateOperationState_CONFIG_UPDATE_OPERATION_STATE_FAILED:
		return types.ConfigUpdateOperationStateFailed
	case pb.ConfigUpdateOperationState_CONFIG_UPDATE_OPERATION_STATE_SUPERSEDED:
		return types.ConfigUpdateOperationStateSuperseded
	case pb.ConfigUpdateOperationState_CONFIG_UPDATE_OPERATION_STATE_CANCELLED:
		return types.ConfigUpdateOperationStateCancelled
	default:
		return types.ConfigUpdateOperationStateUnknown
	}
}

func configApplyOutcomeFromProto(v pb.ConfigApplyOutcome) types.ConfigApplyOutcome {
	switch v {
	case pb.ConfigApplyOutcome_CONFIG_APPLY_OUTCOME_UNSPECIFIED:
		return ""
	case pb.ConfigApplyOutcome_CONFIG_APPLY_OUTCOME_APPLIED:
		return types.ConfigApplyOutcomeApplied
	case pb.ConfigApplyOutcome_CONFIG_APPLY_OUTCOME_IGNORED_DUPLICATE:
		return types.ConfigApplyOutcomeIgnoredDuplicate
	case pb.ConfigApplyOutcome_CONFIG_APPLY_OUTCOME_IGNORED_STALE:
		return types.ConfigApplyOutcomeIgnoredStale
	case pb.ConfigApplyOutcome_CONFIG_APPLY_OUTCOME_RETAINED_LOCAL_OVERRIDE:
		return types.ConfigApplyOutcomeRetainedLocalOverride
	case pb.ConfigApplyOutcome_CONFIG_APPLY_OUTCOME_DEGRADED:
		return types.ConfigApplyOutcomeDegraded
	case pb.ConfigApplyOutcome_CONFIG_APPLY_OUTCOME_FAILED_RETAINED_LAST_KNOWN_GOOD:
		return types.ConfigApplyOutcomeFailedRetainedLastKnownGood
	case pb.ConfigApplyOutcome_CONFIG_APPLY_OUTCOME_FAILED_CLOSED:
		return types.ConfigApplyOutcomeFailedClosed
	case pb.ConfigApplyOutcome_CONFIG_APPLY_OUTCOME_UNSUPPORTED:
		return types.ConfigApplyOutcomeUnsupported
	default:
		return types.ConfigApplyOutcomeUnknown
	}
}
