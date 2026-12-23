// SPDX-License-Identifier: Apache-2.0

package types

import "time"

// ProviderMutationKind says what a provider mutation receipt records.
type ProviderMutationKind string

// ProviderMutationKind values.
const (
	ProviderMutationKindAttach  ProviderMutationKind = "attach"
	ProviderMutationKindDetach  ProviderMutationKind = "detach"
	ProviderMutationKindUpdate  ProviderMutationKind = "update"
	ProviderMutationKindObserve ProviderMutationKind = "observe"
	ProviderMutationKindUnknown ProviderMutationKind = "unknown"
)

// ProviderReadinessState is where a provider mutation stands on the sandbox.
type ProviderReadinessState string

// ProviderReadinessState values.
const (
	ProviderReadinessStatePersisted  ProviderReadinessState = "persisted"
	ProviderReadinessStatePending    ProviderReadinessState = "pending"
	ProviderReadinessStateReady      ProviderReadinessState = "ready"
	ProviderReadinessStateWithheld   ProviderReadinessState = "withheld"
	ProviderReadinessStateRevoked    ProviderReadinessState = "revoked"
	ProviderReadinessStateFailed     ProviderReadinessState = "failed"
	ProviderReadinessStateSuperseded ProviderReadinessState = "superseded"
	ProviderReadinessStateUnknown    ProviderReadinessState = "unknown"
)

// ProviderReadinessReason explains a provider readiness state.
type ProviderReadinessReason string

// ProviderReadinessReason values.
const (
	ProviderReadinessReasonWaitingForSupervisor    ProviderReadinessReason = "waiting_for_supervisor"
	ProviderReadinessReasonWaitingForCredentials   ProviderReadinessReason = "waiting_for_credentials"
	ProviderReadinessReasonWaitingForPolicy        ProviderReadinessReason = "waiting_for_policy"
	ProviderReadinessReasonWaitingForProcess       ProviderReadinessReason = "waiting_for_process"
	ProviderReadinessReasonUnsupportedSupervisor   ProviderReadinessReason = "unsupported_supervisor"
	ProviderReadinessReasonCredentialsWithheld     ProviderReadinessReason = "credentials_withheld"
	ProviderReadinessReasonCredentialInstallFailed ProviderReadinessReason = "credential_install_failed"
	ProviderReadinessReasonPolicyActivationFailed  ProviderReadinessReason = "policy_activation_failed"
	ProviderReadinessReasonProcessInstallFailed    ProviderReadinessReason = "process_install_failed"
	ProviderReadinessReasonSupervisorDisconnected  ProviderReadinessReason = "supervisor_disconnected"
	ProviderReadinessReasonSupervisorLeaseExpired  ProviderReadinessReason = "supervisor_lease_expired"
	ProviderReadinessReasonDesiredStateChanged     ProviderReadinessReason = "desired_state_changed"
	ProviderReadinessReasonCredentialExpired       ProviderReadinessReason = "credential_expired"
	ProviderReadinessReasonLocalPolicy             ProviderReadinessReason = "local_policy"
	ProviderReadinessReasonSnapshotMismatch        ProviderReadinessReason = "snapshot_mismatch"
	ProviderReadinessReasonUnknown                 ProviderReadinessReason = "unknown"
)

// ConfigComponent names the part of sandbox configuration an operation changes.
type ConfigComponent string

// ConfigComponent values.
const (
	ConfigComponentSandboxConfig       ConfigComponent = "sandbox_config"
	ConfigComponentProviderEnvironment ConfigComponent = "provider_environment"
	ConfigComponentUnknown             ConfigComponent = "unknown"
)

// ConfigUpdateOperationState is the lifecycle state of a configuration update.
type ConfigUpdateOperationState string

// ConfigUpdateOperationState values.
const (
	ConfigUpdateOperationStatePending    ConfigUpdateOperationState = "pending"
	ConfigUpdateOperationStateApplied    ConfigUpdateOperationState = "applied"
	ConfigUpdateOperationStateInactive   ConfigUpdateOperationState = "inactive"
	ConfigUpdateOperationStateFailed     ConfigUpdateOperationState = "failed"
	ConfigUpdateOperationStateSuperseded ConfigUpdateOperationState = "superseded"
	ConfigUpdateOperationStateCancelled  ConfigUpdateOperationState = "cancelled"
	ConfigUpdateOperationStateUnknown    ConfigUpdateOperationState = "unknown"
)

// ConfigApplyOutcome is what the supervisor did with a configuration update.
type ConfigApplyOutcome string

// ConfigApplyOutcome values.
const (
	ConfigApplyOutcomeApplied                     ConfigApplyOutcome = "applied"
	ConfigApplyOutcomeIgnoredDuplicate            ConfigApplyOutcome = "ignored_duplicate"
	ConfigApplyOutcomeIgnoredStale                ConfigApplyOutcome = "ignored_stale"
	ConfigApplyOutcomeRetainedLocalOverride       ConfigApplyOutcome = "retained_local_override"
	ConfigApplyOutcomeDegraded                    ConfigApplyOutcome = "degraded"
	ConfigApplyOutcomeFailedRetainedLastKnownGood ConfigApplyOutcome = "failed_retained_last_known_good"
	ConfigApplyOutcomeFailedClosed                ConfigApplyOutcome = "failed_closed"
	ConfigApplyOutcomeUnsupported                 ConfigApplyOutcome = "unsupported"
	ConfigApplyOutcomeUnknown                     ConfigApplyOutcome = "unknown"
)

// ProviderDesiredIdentity is the authority a provider mutation asks for.
type ProviderDesiredIdentity struct {
	SandboxID       string
	Sandbox         string
	AttachmentEpoch string
	// ProviderID is empty for a detached provider.
	ProviderID              string
	ProviderResourceVersion uint64
	ProviderEnvRevision     uint64
	ConfigRevision          uint64
	PolicyHash              string
}

// ProviderMutationReceipt records one persisted provider mutation.
type ProviderMutationReceipt struct {
	ReceiptID string
	// MutationID is shared by every sandbox receipt from one provider update.
	MutationID  string
	Provider    string
	Workspace   string
	Kind        ProviderMutationKind
	Desired     *ProviderDesiredIdentity
	PersistedAt time.Time
}

// ProviderReadinessObservation is evidence the supervisor reported.
type ProviderReadinessObservation struct {
	SessionID string
	// Sequence is monotonic only within one supervisor connection.
	Sequence                   uint64
	AttachmentEpoch            string
	ProviderEnvRevision        uint64
	ConfigRevision             uint64
	PolicyHash                 string
	CredentialsInstalled       bool
	PolicyActive               bool
	LaunchEnvironmentInstalled bool
	ProcessInstanceID          string
	Reason                     ProviderReadinessReason
}

// SandboxConfigRevision identifies an effective sandbox configuration.
type SandboxConfigRevision struct {
	ConfigRevision      uint64
	PolicyVersion       uint32
	PolicySource        PolicySource
	GlobalPolicyVersion uint32
	SettingsRevision    uint64
}

// ConfigSnapshotRevision identifies one component revision. At most one field
// is set. Revisions are equality tokens and are not ordered.
type ConfigSnapshotRevision struct {
	SandboxConfig       *SandboxConfigRevision
	ProviderEnvironment *uint64
	ProviderTarget      *ProviderDesiredIdentity
}

// ConfigUpdateOperation is the durable record of one configuration update.
type ConfigUpdateOperation struct {
	OperationID    string
	SandboxID      string
	Component      ConfigComponent
	TargetRevision *ConfigSnapshotRevision
	State          ConfigUpdateOperationState
	Outcome        ConfigApplyOutcome
	SanitizedError string
	CreatedAt      time.Time
	UpdatedAt      time.Time
	CompletedAt    time.Time
}

// ProviderReadinessStatus reports whether a provider mutation reached a sandbox.
type ProviderReadinessStatus struct {
	Receipt           *ProviderMutationReceipt
	State             ProviderReadinessState
	Reason            ProviderReadinessReason
	Observed          *ProviderReadinessObservation
	NetworkInstanceID string
	// ObservedAt is zero until the current supervisor session supplies
	// accepted evidence.
	ObservedAt  time.Time
	EvaluatedAt time.Time
	Operation   *ConfigUpdateOperation
}
