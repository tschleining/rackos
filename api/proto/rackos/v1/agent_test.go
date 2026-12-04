package rackosv1

import (
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	timestamppb "google.golang.org/protobuf/types/known/timestamppb"
)

func TestEnrollRequestRoundTrip(t *testing.T) {
	original := &EnrollRequest{
		Device: &DeviceInfo{
			Hostname:     "server-01",
			Os:           "linux",
			Architecture: "amd64",
			AgentVersion: "0.1.0-dev",
		},
	}

	data, err := proto.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}

	decoded := &EnrollRequest{}

	if err := proto.Unmarshal(data, decoded); err != nil {
		t.Fatal(err)
	}

	if !proto.Equal(original, decoded) {
		t.Fatal("decoded message differs from original")
	}
}

func TestHeartbeatRequestRoundTrip(t *testing.T) {
	original := &HeartbeatRequest{
		DeviceId: "e2a104d8-9c72-4b31-8fa2-63001b24c9e8",
	}

	data, err := proto.Marshal(original)
	if err != nil {
		t.Fatal(err)
	}

	decoded := &HeartbeatRequest{}

	if err := proto.Unmarshal(data, decoded); err != nil {
		t.Fatal(err)
	}

	if !proto.Equal(original, decoded) {
		t.Fatal("decoded heartbeat differs from original")
	}
}

func TestAgentServiceContract(t *testing.T) {
	if AgentService_ServiceDesc.ServiceName != "rackos.v1.AgentService" {
		t.Fatal("unexpected agent service name")
	}

	expected := map[string]bool{
		"Enroll":               false,
		"SubmitEnrollment":     false,
		"GetEnrollmentStatus":  false,
		"CompleteEnrollment":   false,
		"Heartbeat":            false,
		"ReportInventory":      false,
		"ReportPerformance":    false,
		"ProvisionCertificate": false,
		"RenewCertificate":     false,
	}

	for _, method := range AgentService_ServiceDesc.Methods {
		found, exists := expected[method.MethodName]

		if !exists {
			t.Errorf(
				"unexpected RPC method: %s",
				method.MethodName,
			)
			continue
		}

		if found {
			t.Errorf(
				"duplicate RPC method: %s",
				method.MethodName,
			)
		}

		expected[method.MethodName] = true
	}

	for name, found := range expected {
		if !found {
			t.Errorf("missing RPC method: %s", name)
		}
	}

	if len(AgentService_ServiceDesc.Methods) != len(expected) {
		t.Fatal("unexpected RPC method count")
	}

	if len(AgentService_ServiceDesc.Streams) != 0 {
		t.Fatal("unexpected streaming RPC methods")
	}
}
func TestEnrollmentMessagesRoundTrip(t *testing.T) {
	tests := []struct {
		name     string
		original proto.Message
		decoded  proto.Message
	}{
		{
			name: "submission request",
			original: &SubmitEnrollmentRequest{
				RequestId:    "00000000000000000000000000000001",
				PendingToken: "test-pending-credential",
				Device: &DeviceInfo{
					Hostname:     "server-01",
					Os:           "linux",
					Architecture: "amd64",
					AgentVersion: "0.1.0-dev",
				},
			},
			decoded: &SubmitEnrollmentRequest{},
		},
		{
			name: "status request",
			original: &GetEnrollmentStatusRequest{
				RequestId: "00000000000000000000000000000001",
			},
			decoded: &GetEnrollmentStatusRequest{},
		},
		{
			name: "status response",
			original: &EnrollmentStatusResponse{
				RequestId:      "00000000000000000000000000000001",
				InstallationId: "test-installation",
				State:          EnrollmentState_ENROLLMENT_STATE_PENDING,
				ExpiresAt: timestamppb.New(
					time.UnixMilli(1760000000000),
				),
			},
			decoded: &EnrollmentStatusResponse{},
		},
		{
			name: "completion request",
			original: &CompleteEnrollmentRequest{
				RequestId:  "00000000000000000000000000000001",
				AgentToken: "test-monitoring-credential",
			},
			decoded: &CompleteEnrollmentRequest{},
		},
		{
			name: "completion response",
			original: &CompleteEnrollmentResponse{
				RequestId:                "00000000000000000000000000000001",
				DeviceId:                 "00000000-0000-4000-8000-000000000001",
				InstallationId:           "test-installation",
				HeartbeatIntervalSeconds: 30,
			},
			decoded: &CompleteEnrollmentResponse{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			data, err := proto.Marshal(test.original)
			if err != nil {
				t.Fatal(err)
			}

			if err := proto.Unmarshal(
				data, test.decoded,
			); err != nil {
				t.Fatal(err)
			}

			if !proto.Equal(
				test.original, test.decoded,
			) {
				t.Fatal("decoded message differs from original")
			}
		})
	}
}

func TestEnrollmentStateValues(t *testing.T) {
	expected := []EnrollmentState{
		EnrollmentState_ENROLLMENT_STATE_UNSPECIFIED,
		EnrollmentState_ENROLLMENT_STATE_PENDING,
		EnrollmentState_ENROLLMENT_STATE_APPROVED,
		EnrollmentState_ENROLLMENT_STATE_REJECTED,
		EnrollmentState_ENROLLMENT_STATE_EXPIRED,
		EnrollmentState_ENROLLMENT_STATE_COMPLETED,
	}

	for value, state := range expected {
		if int(state) != value {
			t.Fatalf(
				"unexpected enrollment state value: %v",
				state,
			)
		}
	}

	var response EnrollmentStatusResponse

	if response.GetState() !=
		EnrollmentState_ENROLLMENT_STATE_UNSPECIFIED {
		t.Fatal("missing state must not imply approval")
	}
}
