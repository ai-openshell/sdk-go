// SPDX-License-Identifier: Apache-2.0

package converter

import (
	"testing"
	"time"

	"github.com/ai-openshell/sdk-go/openshell/v1/types"
	pb "github.com/ai-openshell/sdk-go/proto/openshellv1"
	sbv1 "github.com/ai-openshell/sdk-go/proto/sandboxv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func TestProviderReadinessStatusFromProto(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	got := ProviderReadinessStatusFromProto(&pb.ProviderReadinessStatus{
		Receipt: &pb.ProviderMutationReceipt{
			ReceiptId:     "r1",
			MutationId:    "m1",
			Provider:      "prov",
			Workspace:     "default",
			Kind:          pb.ProviderMutationKind_PROVIDER_MUTATION_KIND_ATTACH,
			Desired:       &pb.ProviderDesiredIdentity{SandboxId: "sb1", PolicyHash: "h"},
			PersistedTime: timestamppb.New(now),
		},
		State:  pb.ProviderReadinessState_PROVIDER_READINESS_STATE_PENDING,
		Reason: pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_WAITING_FOR_SUPERVISOR,
		Observed: &pb.ProviderReadinessObservation{
			Sequence:             7,
			CredentialsInstalled: true,
			Reason:               pb.ProviderReadinessReason_PROVIDER_READINESS_REASON_WAITING_FOR_POLICY,
		},
		NetworkInstanceId: "net",
		ObservedTime:      timestamppb.New(now),
		Operation: &pb.ConfigUpdateOperation{
			OperationId: "op",
			Component:   pb.ConfigComponent_CONFIG_COMPONENT_PROVIDER_ENVIRONMENT,
			State:       pb.ConfigUpdateOperationState_CONFIG_UPDATE_OPERATION_STATE_APPLIED,
			Outcome:     pb.ConfigApplyOutcome_CONFIG_APPLY_OUTCOME_FAILED_CLOSED,
		},
	})

	require.NotNil(t, got)
	assert.Equal(t, types.ProviderReadinessStatePending, got.State)
	assert.Equal(t, types.ProviderReadinessReasonWaitingForSupervisor, got.Reason)
	assert.Equal(t, "net", got.NetworkInstanceID)
	assert.Equal(t, now, got.ObservedAt)
	assert.True(t, got.EvaluatedAt.IsZero())
	require.NotNil(t, got.Receipt)
	assert.Equal(t, "r1", got.Receipt.ReceiptID)
	assert.Equal(t, types.ProviderMutationKindAttach, got.Receipt.Kind)
	assert.Equal(t, now, got.Receipt.PersistedAt)
	require.NotNil(t, got.Receipt.Desired)
	assert.Equal(t, "sb1", got.Receipt.Desired.SandboxID)
	require.NotNil(t, got.Observed)
	assert.Equal(t, uint64(7), got.Observed.Sequence)
	assert.True(t, got.Observed.CredentialsInstalled)
	assert.Equal(t, types.ProviderReadinessReasonWaitingForPolicy, got.Observed.Reason)
	require.NotNil(t, got.Operation)
	assert.Equal(t, types.ConfigComponentProviderEnvironment, got.Operation.Component)
	assert.Equal(t, types.ConfigUpdateOperationStateApplied, got.Operation.State)
	assert.Equal(t, types.ConfigApplyOutcomeFailedClosed, got.Operation.Outcome)
}

func TestProviderReadinessStatusFromProto_NilAndUnspecified(t *testing.T) {
	assert.Nil(t, ProviderReadinessStatusFromProto(nil))

	got := ProviderReadinessStatusFromProto(&pb.ProviderReadinessStatus{})
	require.NotNil(t, got)
	assert.Empty(t, got.State)
	assert.Empty(t, got.Reason)
	assert.Nil(t, got.Receipt)
	assert.Nil(t, got.Observed)
	assert.Nil(t, got.Operation)
}

func TestConverterCoversAllProtoFields_ProviderReadiness(t *testing.T) {
	assertAllFieldsCovered(t, (&pb.ProviderReadinessStatus{}).ProtoReflect().Descriptor(), fieldSet{
		"receipt": true, "state": true, "reason": true, "observed": true,
		"network_instance_id": true, "observed_time": true, "evaluated_time": true,
		"operation": true,
	}, nil)
	assertAllFieldsCovered(t, (&pb.ProviderMutationReceipt{}).ProtoReflect().Descriptor(), fieldSet{
		"receipt_id": true, "mutation_id": true, "provider": true, "workspace": true,
		"kind": true, "desired": true, "persisted_time": true,
	}, nil)
	assertAllFieldsCovered(t, (&pb.ProviderDesiredIdentity{}).ProtoReflect().Descriptor(), fieldSet{
		"sandbox_id": true, "sandbox": true, "attachment_epoch": true, "provider_id": true,
		"provider_resource_version": true, "provider_env_revision": true,
		"config_revision": true, "policy_hash": true,
	}, nil)
	assertAllFieldsCovered(t, (&pb.ProviderReadinessObservation{}).ProtoReflect().Descriptor(), fieldSet{
		"session_id": true, "sequence": true, "attachment_epoch": true,
		"provider_env_revision": true, "config_revision": true, "policy_hash": true,
		"credentials_installed": true, "policy_active": true,
		"launch_environment_installed": true, "process_instance_id": true, "reason": true,
	}, nil)
	assertAllFieldsCovered(t, (&pb.ConfigUpdateOperation{}).ProtoReflect().Descriptor(), fieldSet{
		"operation_id": true, "sandbox_id": true, "component": true, "state": true,
		"outcome": true, "sanitized_error": true, "created_time": true,
		"updated_time": true, "completed_time": true, "target_revision": true,
	}, nil)
	assertAllFieldsCovered(t, (&pb.ConfigSnapshotRevision{}).ProtoReflect().Descriptor(), fieldSet{
		"sandbox_config": true, "provider_environment": true, "provider_target": true,
	}, nil)
	assertAllFieldsCovered(t, (&pb.SandboxConfigRevision{}).ProtoReflect().Descriptor(), fieldSet{
		"config_revision": true, "policy_version": true, "policy_source": true,
		"global_policy_version": true, "settings_revision": true,
	}, nil)
}

func TestConfigSnapshotRevisionFromProto(t *testing.T) {
	assert.Nil(t, configSnapshotRevisionFromProto(nil))

	got := configSnapshotRevisionFromProto(&pb.ConfigSnapshotRevision{
		Component: &pb.ConfigSnapshotRevision_SandboxConfig{SandboxConfig: &pb.SandboxConfigRevision{
			ConfigRevision: 3, PolicySource: sbv1.PolicySource_POLICY_SOURCE_GLOBAL,
		}},
	})
	require.NotNil(t, got.SandboxConfig)
	assert.Equal(t, uint64(3), got.SandboxConfig.ConfigRevision)
	assert.Equal(t, types.PolicySourceGlobal, got.SandboxConfig.PolicySource)

	got = configSnapshotRevisionFromProto(&pb.ConfigSnapshotRevision{
		Component: &pb.ConfigSnapshotRevision_ProviderEnvironment{ProviderEnvironment: 9},
	})
	require.NotNil(t, got.ProviderEnvironment)
	assert.Equal(t, uint64(9), *got.ProviderEnvironment)

	got = configSnapshotRevisionFromProto(&pb.ConfigSnapshotRevision{
		Component: &pb.ConfigSnapshotRevision_ProviderTarget{ProviderTarget: &pb.ProviderDesiredIdentity{SandboxId: "sb1"}},
	})
	require.NotNil(t, got.ProviderTarget)
	assert.Equal(t, "sb1", got.ProviderTarget.SandboxID)
}

func TestProviderReadinessStatusFromProto_UnknownEnum(t *testing.T) {
	got := ProviderReadinessStatusFromProto(&pb.ProviderReadinessStatus{State: 42, Reason: 42})
	assert.Equal(t, types.ProviderReadinessStateUnknown, got.State)
	assert.Equal(t, types.ProviderReadinessReasonUnknown, got.Reason)
}
