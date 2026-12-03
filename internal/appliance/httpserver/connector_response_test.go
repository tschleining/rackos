package httpserver

import (
	"encoding/json"
	"errors"
	"math"
	"net/netip"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/connectors"
)

const testConnectorResponseID = "00000000-0000-4000-8000-000000000001"

func testConnectorResponseState() connectors.ConnectorCredentialState {
	now := time.Date(
		2026, 12, 2,
		12, 0, 0, 0,
		time.UTC,
	)

	return connectors.ConnectorCredentialState{
		Connector: connectors.Connector{
			ID:       testConnectorResponseID,
			Revision: 1,

			Config: connectors.ConnectorConfig{
				Name: "Proxmox Homelab",
				Type: connectors.TypeProxmox,

				Address: netip.MustParseAddr(
					"192.168.1.10",
				),

				Port:       8006,
				ServerName: "pve.home.arpa",

				Interval: 60 * time.Second,
				Timeout:  15 * time.Second,

				Enabled: false,
			},

			CreatedAt: now,
			UpdatedAt: now,
		},
	}
}

func testConnectorCollectionSummary() connectors.CollectionSummary {
	startedAt :=
		testConnectorResponseState().
			Connector.UpdatedAt.Add(time.Second)

	count := 4

	return connectors.CollectionSummary{
		ConnectorID: testConnectorResponseID,
		Revision:    1,
		Sequence:    42,

		StartedAt: startedAt,

		CompletedAt: startedAt.Add(
			50 * time.Millisecond,
		),

		Duration:       50 * time.Millisecond,
		Classification: connectors.CollectionSuccess,
		ResourceCount:  &count,
	}
}

func connectorResponseObject(
	t *testing.T,
	value any,
) map[string]json.RawMessage {
	t.Helper()

	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}

	var object map[string]json.RawMessage

	if err := json.Unmarshal(
		data,
		&object,
	); err != nil {
		t.Fatal(err)
	}

	if object == nil {
		t.Fatal("expected JSON object")
	}

	return object
}

func requireConnectorResponseObject(
	t *testing.T,
	object map[string]json.RawMessage,
	expected map[string]string,
) {
	t.Helper()

	if len(object) != len(expected) {
		t.Fatalf(
			"expected %d JSON fields, got %d",
			len(expected),
			len(object),
		)
	}

	for field, value := range expected {
		actual, exists := object[field]

		if !exists {
			t.Fatalf(
				"missing JSON field %q",
				field,
			)
		}

		if string(actual) != value {
			t.Fatalf(
				"field %q: expected %s, got %s",
				field,
				value,
				actual,
			)
		}
	}
}
func TestConnectorResponseConfiguration(
	t *testing.T,
) {
	response, err := toConnectorConfigResponse(
		testConnectorResponseState(),
	)
	if err != nil {
		t.Fatal(err)
	}

	requireConnectorResponseObject(
		t,
		connectorResponseObject(t, response),
		map[string]string{
			"id": `"` + testConnectorResponseID + `"`,

			"revision":                `"1"`,
			"name":                    `"Proxmox Homelab"`,
			"type":                    `"proxmox"`,
			"address":                 `"192.168.1.10"`,
			"port":                    "8006",
			"server_name":             `"pve.home.arpa"`,
			"interval_seconds":        "60",
			"timeout_seconds":         "15",
			"enabled":                 "false",
			"credentials_provisioned": "false",
			"credential_generation":   `"0"`,
			"created_at":              `"2026-12-02T12:00:00Z"`,
			"updated_at":              `"2026-12-02T12:00:00Z"`,
		},
	)
}

func TestConnectorResponseNumericPrecision(
	t *testing.T,
) {
	state := testConnectorResponseState()

	state.Connector.Revision = math.MaxInt64
	state.Generation = math.MaxInt64
	state.Provisioned = true

	response, err := toConnectorConfigResponse(
		state,
	)
	if err != nil {
		t.Fatal(err)
	}

	const expected = "9223372036854775807"

	if response.Revision != expected ||
		response.CredentialGeneration != expected {
		t.Fatal("connector integer precision was lost")
	}

	summary := testConnectorCollectionSummary()

	summary.Revision = math.MaxInt64
	summary.Sequence = math.MaxInt64

	collection, err :=
		toConnectorCollectionResponse(summary)

	if err != nil {
		t.Fatal(err)
	}

	if collection.Revision != expected ||
		collection.Sequence != expected {
		t.Fatal("collection integer precision was lost")
	}

	object := connectorResponseObject(
		t,
		collection,
	)

	for _, field := range []string{
		"revision",
		"sequence",
	} {
		if string(object[field]) != `"`+expected+`"` {
			t.Fatal("collection integer was not serialized as a string")
		}
	}
}
func TestConnectorResponseRejectsInvalidConfiguration(
	t *testing.T,
) {
	tests := []struct {
		name   string
		change func(*connectors.ConnectorCredentialState)
	}{
		{
			"invalid identity",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.ID = "invalid"
			},
		},
		{
			"invalid revision",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Revision = 0
			},
		},
		{
			"invalid port",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Config.Port = 0
			},
		},
		{
			"invalid timestamp",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.CreatedAt = time.Time{}
			},
		},
		{
			"negative generation",
			func(s *connectors.ConnectorCredentialState) {
				s.Generation = -1
			},
		},
		{
			"provisioned without generation",
			func(s *connectors.ConnectorCredentialState) {
				s.Provisioned = true
			},
		},
		{
			"enabled without credentials",
			func(s *connectors.ConnectorCredentialState) {
				s.Connector.Config.Enabled = true
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := testConnectorResponseState()

			tt.change(&state)

			response, err :=
				toConnectorConfigResponse(state)

			if !errors.Is(
				err,
				errInvalidConnectorResponse,
			) || response != (connectorConfigResponse{}) {
				t.Fatal("invalid connector response accepted")
			}
		})
	}
}
func TestConnectorResponseEmptyList(t *testing.T) {
	response, err := toConnectorListResponse(nil)
	if err != nil {
		t.Fatal(err)
	}

	requireConnectorResponseObject(
		t,
		connectorResponseObject(t, response),
		map[string]string{
			"connectors": "[]",
			"total":      "0",
		},
	)
}

func TestConnectorResponseListOrdering(t *testing.T) {
	first := testConnectorResponseState()

	second := first

	second.Connector.ID =
		"00000000-0000-4000-8000-000000000002"

	second.Connector.Config.Name = "Second Proxmox"

	response, err := toConnectorListResponse(
		[]connectors.ConnectorCredentialState{
			second,
			first,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if response.Total != 2 ||
		len(response.Connectors) != 2 ||
		response.Connectors[0].ID !=
			second.Connector.ID ||
		response.Connectors[1].ID !=
			first.Connector.ID {
		t.Fatal("connector list ordering was not preserved")
	}
}

func TestConnectorResponseRejectsInvalidList(
	t *testing.T,
) {
	valid := testConnectorResponseState()

	invalid := valid
	invalid.Connector.ID = "invalid"

	tests := [][]connectors.ConnectorCredentialState{
		{
			valid,
			valid,
		},
		{
			valid,
			invalid,
		},
		make(
			[]connectors.ConnectorCredentialState,
			connectors.MaxStoredConnectors+1,
		),
	}

	for _, states := range tests {
		response, err :=
			toConnectorListResponse(states)

		if !errors.Is(
			err,
			errInvalidConnectorResponse,
		) {
			t.Fatal("invalid connector list accepted")
		}

		if response.Connectors != nil ||
			response.Total != 0 {
			t.Fatal("invalid inventory returned partial response")
		}
	}
}
func TestConnectorResponseCollection(
	t *testing.T,
) {
	summary := testConnectorCollectionSummary()

	response, err :=
		toConnectorCollectionResponse(summary)

	if err != nil {
		t.Fatal(err)
	}

	requireConnectorResponseObject(
		t,
		connectorResponseObject(t, response),
		map[string]string{
			"connector_id": `"` +
				testConnectorResponseID + `"`,

			"revision":        `"1"`,
			"sequence":        `"42"`,
			"started_at":      `"2026-12-02T12:00:01Z"`,
			"completed_at":    `"2026-12-02T12:00:01.05Z"`,
			"duration_millis": "50",
			"classification":  `"success"`,
			"resource_count":  "4",
		},
	)

	// Response conversion must not retain
	// mutable repository count references.
	*summary.ResourceCount = 9

	if response.ResourceCount == nil ||
		*response.ResourceCount != 4 {
		t.Fatal("response retained mutable repository state")
	}
}

func TestConnectorResponseCollectionCounts(
	t *testing.T,
) {
	summary := testConnectorCollectionSummary()

	zero := 0
	summary.ResourceCount = &zero

	response, err :=
		toConnectorCollectionResponse(summary)

	if err != nil {
		t.Fatal(err)
	}

	object := connectorResponseObject(
		t,
		response,
	)

	if string(object["resource_count"]) != "0" {
		t.Fatal("empty successful collection lost its count")
	}

	summary.Classification =
		connectors.CollectionHTTPStatusFailure

	summary.ResourceCount = nil

	response, err =
		toConnectorCollectionResponse(summary)

	if err != nil {
		t.Fatal(err)
	}

	object = connectorResponseObject(
		t,
		response,
	)

	if string(object["resource_count"]) != "null" {
		t.Fatal("failed collection returned resource count")
	}
}
func TestConnectorResponseRejectsInvalidCollection(
	t *testing.T,
) {
	tests := []struct {
		name   string
		change func(*connectors.CollectionSummary)
	}{
		{
			"invalid identity",
			func(s *connectors.CollectionSummary) {
				s.ConnectorID = "invalid"
			},
		},
		{
			"invalid sequence",
			func(s *connectors.CollectionSummary) {
				s.Sequence = 0
			},
		},
		{
			"invalid revision",
			func(s *connectors.CollectionSummary) {
				s.Revision = 0
			},
		},
		{
			"invalid classification",
			func(s *connectors.CollectionSummary) {
				s.Classification = "unsupported"
			},
		},
		{
			"negative duration",
			func(s *connectors.CollectionSummary) {
				s.Duration = -time.Millisecond
			},
		},
		{
			"missing success count",
			func(s *connectors.CollectionSummary) {
				s.ResourceCount = nil
			},
		},
		{
			"negative resource count",
			func(s *connectors.CollectionSummary) {
				*s.ResourceCount = -1
			},
		},
		{
			"excessive resource count",
			func(s *connectors.CollectionSummary) {
				*s.ResourceCount = 4097
			},
		},
		{
			"failure with resource count",
			func(s *connectors.CollectionSummary) {
				s.Classification =
					connectors.CollectionHTTPStatusFailure
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			summary :=
				testConnectorCollectionSummary()

			tt.change(&summary)

			response, err :=
				toConnectorCollectionResponse(
					summary,
				)

			if !errors.Is(
				err,
				errInvalidConnectorResponse,
			) || response != (connectorCollectionResponse{}) {
				t.Fatal("invalid collection response accepted")
			}
		})
	}
}
func TestConnectorResponseHistory(t *testing.T) {
	latest := testConnectorCollectionSummary()
	latest.Revision = 3

	previous := testConnectorCollectionSummary()
	previous.Revision = 2
	previous.Sequence = 41

	response, err := toConnectorHistoryResponse(
		testConnectorResponseID,
		[]connectors.CollectionSummary{
			latest,
			previous,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if len(response.Results) != 2 ||
		response.Results[0].Sequence != "42" ||
		response.Results[0].Revision != "3" ||
		response.Results[1].Sequence != "41" ||
		response.Results[1].Revision != "2" {
		t.Fatal("historical collection ordering was lost")
	}
}

func TestConnectorResponseEmptyHistory(t *testing.T) {
	response, err := toConnectorHistoryResponse(
		testConnectorResponseID,
		nil,
	)
	if err != nil {
		t.Fatal(err)
	}

	requireConnectorResponseObject(
		t,
		connectorResponseObject(t, response),
		map[string]string{
			"results": "[]",
		},
	)
}

func TestConnectorResponseRejectsInvalidHistory(
	t *testing.T,
) {
	latest := testConnectorCollectionSummary()

	unrelated := latest

	unrelated.ConnectorID =
		"00000000-0000-4000-8000-000000000002"

	ascending := latest
	ascending.Sequence++

	tests := [][]connectors.CollectionSummary{
		{
			latest,
			latest,
		},
		{
			latest,
			unrelated,
		},
		{
			latest,
			ascending,
		},
		make(
			[]connectors.CollectionSummary,
			connectors.MaxCollectionHistory+1,
		),
	}

	for _, summaries := range tests {
		response, err :=
			toConnectorHistoryResponse(
				testConnectorResponseID,
				summaries,
			)

		if !errors.Is(
			err,
			errInvalidConnectorResponse,
		) {
			t.Fatal("invalid collection history accepted")
		}

		if response.Results != nil {
			t.Fatal("invalid history returned partial results")
		}
	}
}
func testConnectorResponseResource() connectors.Resource {
	utilization := 0.25

	cpuCount := int64(8)
	memoryUsed := int64(0)
	memoryTotal := int64(34359738368)
	uptime := int64(86400)

	return connectors.Resource{
		Kind:       "node",
		ExternalID: "pve01",
		Name:       "Proxmox node",
		State:      "online",

		Measurements: connectors.ResourceMeasurements{
			CPUUtilization:   &utilization,
			CPUCount:         &cpuCount,
			MemoryUsedBytes:  &memoryUsed,
			MemoryTotalBytes: &memoryTotal,
			UptimeSeconds:    &uptime,
		},
	}
}

func testConnectorResponseObservation() connectors.ConnectorObservation {
	state := testConnectorResponseState()

	state.Connector.Revision = 3
	state.Connector.Config.Enabled = true

	state.Provisioned = true
	state.Generation = 1

	latest := testConnectorCollectionSummary()

	latest.Revision = state.Connector.Revision

	count := 1
	latest.ResourceCount = &count

	snapshot := connectors.ResourceSnapshot{
		Collection: latest,

		Resources: []connectors.Resource{
			testConnectorResponseResource(),
		},
	}

	return connectors.ConnectorObservation{
		State: state,

		Availability: "available",
		Freshness:    "fresh",

		Latest:   &latest,
		Snapshot: &snapshot,
	}
}
func TestConnectorResponseResource(t *testing.T) {
	resource := testConnectorResponseResource()

	response, err := toConnectorResourceResponse(
		resource,
	)
	if err != nil {
		t.Fatal(err)
	}

	object := connectorResponseObject(t, response)

	var measurements map[string]json.RawMessage

	if err := json.Unmarshal(
		object["measurements"],
		&measurements,
	); err != nil {
		t.Fatal(err)
	}

	delete(object, "measurements")

	requireConnectorResponseObject(
		t,
		object,
		map[string]string{
			"kind":           `"node"`,
			"external_id":    `"pve01"`,
			"name":           `"Proxmox node"`,
			"state":          `"online"`,
			"node_id":        `""`,
			"shared_storage": "null",
		},
	)

	requireConnectorResponseObject(
		t,
		measurements,
		map[string]string{
			"cpu_utilization":    "0.25",
			"cpu_count":          `"8"`,
			"memory_used_bytes":  `"0"`,
			"memory_total_bytes": `"34359738368"`,
			"disk_used_bytes":    "null",
			"disk_total_bytes":   "null",
			"uptime_seconds":     `"86400"`,
		},
	)

	// Changing repository-owned measurement
	// values must not modify the response.
	*resource.Measurements.CPUUtilization = 0.75
	*resource.Measurements.MemoryUsedBytes = 1024

	if *response.Measurements.CPUUtilization != 0.25 ||
		*response.Measurements.MemoryUsedBytes != "0" {
		t.Fatal("response retained mutable resource references")
	}
}

func TestConnectorResponseResourceNumericPrecision(
	t *testing.T,
) {
	resource := testConnectorResponseResource()

	maximum := int64(math.MaxInt64)

	resource.Measurements.MemoryTotalBytes = &maximum

	response, err := toConnectorResourceResponse(
		resource,
	)
	if err != nil {
		t.Fatal(err)
	}

	value := response.Measurements.MemoryTotalBytes

	if value == nil ||
		*value != "9223372036854775807" {
		t.Fatal("resource measurement lost integer precision")
	}

	object := connectorResponseObject(
		t,
		response.Measurements,
	)

	if string(object["memory_total_bytes"]) !=
		`"9223372036854775807"` {
		t.Fatal("measurement was not serialized as a string")
	}
}
func TestConnectorResponseResourceOptionalMeasurements(
	t *testing.T,
) {
	shared := false

	resource := connectors.Resource{
		Kind:       "storage",
		ExternalID: "pve01/local-lvm",
		Name:       "local-lvm",
		State:      "available",
		NodeID:     "pve01",

		SharedStorage: &shared,
	}

	response, err := toConnectorResourceResponse(
		resource,
	)
	if err != nil {
		t.Fatal(err)
	}

	object := connectorResponseObject(t, response)

	if string(object["shared_storage"]) != "false" {
		t.Fatal("explicit false storage sharing was lost")
	}

	requireConnectorResponseObject(
		t,
		connectorResponseObject(
			t,
			response.Measurements,
		),
		map[string]string{
			"cpu_utilization":    "null",
			"cpu_count":          "null",
			"memory_used_bytes":  "null",
			"memory_total_bytes": "null",
			"disk_used_bytes":    "null",
			"disk_total_bytes":   "null",
			"uptime_seconds":     "null",
		},
	)

	shared = true

	if response.SharedStorage == nil ||
		*response.SharedStorage {
		t.Fatal("response retained mutable storage metadata")
	}

	// Unknown storage sharing must remain
	// distinguishable from explicitly local storage.
	resource.SharedStorage = nil

	response, err = toConnectorResourceResponse(
		resource,
	)
	if err != nil {
		t.Fatal(err)
	}

	object = connectorResponseObject(t, response)

	if string(object["shared_storage"]) != "null" {
		t.Fatal("unknown storage sharing was not preserved")
	}
}
func TestConnectorResponseRejectsInvalidResource(
	t *testing.T,
) {
	tests := []struct {
		name   string
		change func(*connectors.Resource)
	}{
		{
			"invalid kind",
			func(r *connectors.Resource) {
				r.Kind = "unsupported"
			},
		},
		{
			"missing external identity",
			func(r *connectors.Resource) {
				r.ExternalID = ""
			},
		},
		{
			"incompatible state",
			func(r *connectors.Resource) {
				r.State = "running"
			},
		},
		{
			"invalid CPU utilization",
			func(r *connectors.Resource) {
				value := 1.1

				r.Measurements.CPUUtilization = &value
			},
		},
		{
			"nonfinite CPU utilization",
			func(r *connectors.Resource) {
				value := math.NaN()

				r.Measurements.CPUUtilization = &value
			},
		},
		{
			"negative memory measurement",
			func(r *connectors.Resource) {
				value := int64(-1)

				r.Measurements.MemoryUsedBytes = &value
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resource := testConnectorResponseResource()

			tt.change(&resource)

			response, err :=
				toConnectorResourceResponse(resource)

			if !errors.Is(
				err,
				errInvalidConnectorResponse,
			) || response != (connectorResourceResponse{}) {
				t.Fatal("invalid resource response accepted")
			}
		})
	}
}
func TestConnectorResponseSnapshot(t *testing.T) {
	observation := testConnectorResponseObservation()

	response, err := toConnectorSnapshotResponse(
		*observation.Snapshot,
	)
	if err != nil {
		t.Fatal(err)
	}

	if response.Collection.Sequence != "42" ||
		len(response.Resources) != 1 ||
		response.Resources[0].ExternalID != "pve01" {
		t.Fatal("incorrect resource snapshot response")
	}
}

func TestConnectorResponseEmptySnapshot(t *testing.T) {
	observation := testConnectorResponseObservation()

	snapshot := *observation.Snapshot

	count := 0

	snapshot.Collection.ResourceCount = &count
	snapshot.Resources = []connectors.Resource{}

	response, err := toConnectorSnapshotResponse(
		snapshot,
	)
	if err != nil {
		t.Fatal(err)
	}

	object := connectorResponseObject(t, response)

	if string(object["resources"]) != "[]" {
		t.Fatal("successful empty snapshot was not an array")
	}

	if response.Collection.ResourceCount == nil ||
		*response.Collection.ResourceCount != 0 {
		t.Fatal("successful empty snapshot lost resource count")
	}
}

func TestConnectorResponseRejectsInvalidSnapshot(
	t *testing.T,
) {
	tests := []struct {
		name   string
		change func(*connectors.ResourceSnapshot)
	}{
		{
			"incorrect resource count",
			func(s *connectors.ResourceSnapshot) {
				count := 2

				s.Collection.ResourceCount = &count
			},
		},
		{
			"failed collection",
			func(s *connectors.ResourceSnapshot) {
				s.Collection.Classification =
					connectors.CollectionHTTPStatusFailure

				s.Collection.ResourceCount = nil
			},
		},
		{
			"duplicate resource identity",
			func(s *connectors.ResourceSnapshot) {
				count := 2

				s.Collection.ResourceCount = &count

				s.Resources = append(
					s.Resources,
					s.Resources[0],
				)
			},
		},
		{
			"invalid resource",
			func(s *connectors.ResourceSnapshot) {
				s.Resources[0].ExternalID = ""
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			observation :=
				testConnectorResponseObservation()

			snapshot := *observation.Snapshot

			tt.change(&snapshot)

			response, err :=
				toConnectorSnapshotResponse(snapshot)

			if !errors.Is(
				err,
				errInvalidConnectorResponse,
			) {
				t.Fatal("invalid snapshot accepted")
			}

			if response.Resources != nil ||
				response.Collection !=
					(connectorCollectionResponse{}) {
				t.Fatal("invalid snapshot returned partial resources")
			}
		})
	}
}
func TestConnectorResponseObservationStates(
	t *testing.T,
) {
	tests := []struct {
		name         string
		change       func(*connectors.ConnectorObservation)
		availability string
		freshness    string
		hasLatest    bool
		hasSnapshot  bool
	}{
		{
			name: "successful recent collection",

			change: func(
				o *connectors.ConnectorObservation,
			) {
			},

			availability: "available",
			freshness:    "fresh",
			hasLatest:    true,
			hasSnapshot:  true,
		},
		{
			name: "successful but aged snapshot",

			change: func(
				o *connectors.ConnectorObservation,
			) {
				o.Freshness = "stale"
			},

			availability: "available",
			freshness:    "stale",
			hasLatest:    true,
			hasSnapshot:  true,
		},
		{
			name: "collection failure retains snapshot",

			change: func(
				o *connectors.ConnectorObservation,
			) {
				o.Latest.Sequence++

				o.Latest.Classification =
					connectors.CollectionHTTPStatusFailure

				o.Latest.ResourceCount = nil

				o.Availability = "unavailable"
				o.Freshness = "stale"
			},

			availability: "unavailable",
			freshness:    "stale",
			hasLatest:    true,
			hasSnapshot:  true,
		},
		{
			name: "awaiting initial collection",

			change: func(
				o *connectors.ConnectorObservation,
			) {
				o.Latest = nil
				o.Snapshot = nil

				o.Availability = "unknown"
				o.Freshness = "none"
			},

			availability: "unknown",
			freshness:    "none",
		},
		{
			name: "previous revision snapshot",

			change: func(
				o *connectors.ConnectorObservation,
			) {
				o.State.Connector.Revision++

				o.Availability = "unknown"
				o.Freshness = "stale"
			},

			availability: "unknown",
			freshness:    "stale",
			hasLatest:    true,
			hasSnapshot:  true,
		},
		{
			name: "disabled with retained snapshot",

			change: func(
				o *connectors.ConnectorObservation,
			) {
				o.State.Connector.Revision++
				o.State.Connector.Config.Enabled = false

				o.Availability = "disabled"
				o.Freshness = "inactive"
			},

			availability: "disabled",
			freshness:    "inactive",
			hasLatest:    true,
			hasSnapshot:  true,
		},
		{
			name: "credentials removed",

			change: func(
				o *connectors.ConnectorObservation,
			) {
				o.State.Connector.Revision++
				o.State.Connector.Config.Enabled = false

				o.State.Provisioned = false
				o.Snapshot = nil

				o.Availability = "disabled"
				o.Freshness = "none"
			},

			availability: "disabled",
			freshness:    "none",
			hasLatest:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			observation :=
				testConnectorResponseObservation()

			tt.change(&observation)

			response, err :=
				toConnectorObservationResponse(
					observation,
				)
			if err != nil {
				t.Fatal(err)
			}

			if response.Availability != tt.availability ||
				response.Freshness != tt.freshness ||
				(response.LatestCollection != nil) !=
					tt.hasLatest ||
				(response.Snapshot != nil) !=
					tt.hasSnapshot {
				t.Fatal("authoritative observation state was lost")
			}

			object := connectorResponseObject(
				t,
				response,
			)

			// Configuration fields remain flattened
			// into the observation response.
			if string(object["id"]) !=
				`"`+testConnectorResponseID+`"` {
				t.Fatal("observation lost connector identity")
			}

			if !tt.hasLatest &&
				string(object["latest_collection"]) != "null" {
				t.Fatal("missing latest collection was not null")
			}

			if !tt.hasSnapshot &&
				string(object["snapshot"]) != "null" {
				t.Fatal("missing snapshot was not null")
			}
		})
	}
}
func TestConnectorResponseRejectsInvalidObservation(
	t *testing.T,
) {
	tests := []struct {
		name   string
		change func(*connectors.ConnectorObservation)
	}{
		{
			"unknown availability",
			func(o *connectors.ConnectorObservation) {
				o.Availability = "unsupported"
			},
		},
		{
			"unknown freshness",
			func(o *connectors.ConnectorObservation) {
				o.Freshness = "unsupported"
			},
		},
		{
			"inconsistent availability",
			func(o *connectors.ConnectorObservation) {
				o.Availability = "disabled"
			},
		},
		{
			"missing current successful snapshot",
			func(o *connectors.ConnectorObservation) {
				o.Snapshot = nil
				o.Freshness = "none"
			},
		},
		{
			"snapshot without latest collection",
			func(o *connectors.ConnectorObservation) {
				o.Latest = nil
				o.Availability = "unknown"
			},
		},
		{
			"unrelated latest collection",
			func(o *connectors.ConnectorObservation) {
				o.Latest.ConnectorID =
					"00000000-0000-4000-8000-000000000002"
			},
		},
		{
			"unrelated snapshot",
			func(o *connectors.ConnectorObservation) {
				o.Snapshot.Collection.ConnectorID =
					"00000000-0000-4000-8000-000000000002"
			},
		},
		{
			"future collection revision",
			func(o *connectors.ConnectorObservation) {
				o.Latest.Revision++
			},
		},
		{
			"future snapshot sequence",
			func(o *connectors.ConnectorObservation) {
				o.Snapshot.Collection.Sequence++
			},
		},
		{
			"obsolete fresh snapshot",
			func(o *connectors.ConnectorObservation) {
				o.State.Connector.Revision++
				o.Availability = "unknown"
			},
		},
		{
			"snapshot without credentials",
			func(o *connectors.ConnectorObservation) {
				o.State.Connector.Config.Enabled = false
				o.State.Provisioned = false
				o.Availability = "disabled"
				o.Freshness = "inactive"
			},
		},
		{
			"mismatched collection metadata",
			func(o *connectors.ConnectorObservation) {
				o.Snapshot.Collection.Duration +=
					time.Millisecond
			},
		},
		{
			"failed latest collection marked fresh",
			func(o *connectors.ConnectorObservation) {
				o.Latest.Sequence++

				o.Latest.Classification =
					connectors.CollectionHTTPStatusFailure

				o.Latest.ResourceCount = nil
				o.Availability = "unavailable"
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			observation :=
				testConnectorResponseObservation()

			tt.change(&observation)

			response, err :=
				toConnectorObservationResponse(
					observation,
				)

			if !errors.Is(
				err,
				errInvalidConnectorResponse,
			) {
				t.Fatal("invalid observation accepted")
			}

			if response != (connectorObservationResponse{}) {
				t.Fatal("invalid observation returned partial response")
			}
		})
	}
}
