package proxmox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/tschleining/rackos/internal/appliance/connectors"
)

const (
	MaxClusterResourceRows = 8192

	maxResponseObjectFields = 256
	maxVersionFieldBytes    = 128
	maxResourceTypeBytes    = 64
	maxResourceStatusBytes  = 64

	maxProxmoxVMID int64 = 999999999
)

var ErrResourceLimit = errors.New(
	"Proxmox API resource limit exceeded",
)

// decodeObject decodes an individual JSON object
// while rejecting duplicate field names.
//
// Unknown fields remain available as raw values
// until the caller selects the fields it supports.
//
// Nested objects belonging to ignored fields are
// not interpreted as platform resource data.
func decodeObject(
	raw []byte,
) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(
		bytes.NewReader(raw),
	)

	first, err := decoder.Token()

	if err != nil ||
		first != json.Delim('{') {
		return nil, ErrInvalidResponse
	}

	fields := make(map[string]json.RawMessage)

	for decoder.More() {
		if len(fields) >= maxResponseObjectFields {
			return nil, ErrResourceLimit
		}

		token, err := decoder.Token()

		if err != nil {
			return nil, ErrInvalidResponse
		}

		key, ok := token.(string)

		if !ok {
			return nil, ErrInvalidResponse
		}

		if _, exists := fields[key]; exists {
			return nil, ErrInvalidResponse
		}

		var value json.RawMessage

		if err := decoder.Decode(&value); err != nil {
			return nil, ErrInvalidResponse
		}

		fields[key] = value
	}

	last, err := decoder.Token()

	if err != nil ||
		last != json.Delim('}') {
		return nil, ErrInvalidResponse
	}

	if !decoderAtEnd(decoder) {
		return nil, ErrInvalidResponse
	}

	return fields, nil
}

func decoderAtEnd(decoder *json.Decoder) bool {
	_, err := decoder.Token()

	return errors.Is(err, io.EOF)
}

func absentJSON(raw json.RawMessage) bool {
	return len(raw) == 0 ||
		bytes.Equal(
			bytes.TrimSpace(raw),
			[]byte("null"),
		)
}

// decodeEnvelope extracts the required Proxmox
// data member from a bounded JSON response.
//
// Raw parsing diagnostics are never returned.
func decodeEnvelope(
	body []byte,
) (json.RawMessage, error) {
	if len(body) >
		connectors.MaxHTTPSResponseBodyBytes {
		return nil, ErrResourceLimit
	}

	if len(body) == 0 ||
		!utf8.Valid(body) {
		return nil, ErrInvalidResponse
	}

	fields, err := decodeObject(body)

	if err != nil {
		return nil, err
	}

	data := fields["data"]

	if absentJSON(data) {
		return nil, ErrInvalidResponse
	}

	// An explicit upstream error representation
	// must not be treated as a complete observation.
	if !absentJSON(fields["errors"]) {
		return nil, ErrInvalidResponse
	}

	return data, nil
}

// validAPIText applies bounded text validation
// before platform values enter typed observations.
//
// Replacement characters are rejected to avoid
// accepting malformed escaped Unicode as identity
// or display text.
func validAPIText(
	value string,
	maximum int,
) bool {
	if len(value) == 0 ||
		len(value) > maximum ||
		!utf8.ValidString(value) ||
		strings.TrimSpace(value) != value {
		return false
	}

	for _, character := range value {
		if character == utf8.RuneError ||
			unicode.IsControl(character) ||
			unicode.Is(unicode.Cf, character) ||
			unicode.Is(unicode.Zl, character) ||
			unicode.Is(unicode.Zp, character) {
			return false
		}
	}

	return true
}

func decodeText(
	raw json.RawMessage,
	maximum int,
	required bool,
) (string, error) {
	if absentJSON(raw) {
		if required {
			return "", ErrInvalidResponse
		}

		return "", nil
	}

	var value string

	if err := json.Unmarshal(raw, &value); err != nil {
		return "", ErrInvalidResponse
	}

	if value == "" && !required {
		return "", nil
	}

	if !validAPIText(value, maximum) {
		return "", ErrInvalidResponse
	}

	return value, nil
}

// decodeOptionalNumber accepts finite,
// nonnegative JSON numbers.
func decodeOptionalNumber(
	raw json.RawMessage,
) (*float64, error) {
	if absentJSON(raw) {
		return nil, nil
	}

	var value float64

	if err := json.Unmarshal(raw, &value); err != nil {
		return nil, ErrInvalidResponse
	}

	if math.IsNaN(value) ||
		math.IsInf(value, 0) ||
		value < 0 {
		return nil, ErrInvalidResponse
	}

	return &value, nil
}

// decodeOptionalInteger preserves exact signed
// 64-bit integer precision.
//
// Some Proxmox byte measurements may be encoded
// as decimal strings. String acceptance is
// explicitly enabled only for those fields.
func decodeOptionalInteger(
	raw json.RawMessage,
	allowString bool,
) (*int64, error) {
	if absentJSON(raw) {
		return nil, nil
	}

	raw = bytes.TrimSpace(raw)

	text := string(raw)

	if raw[0] == '"' {
		if !allowString {
			return nil, ErrInvalidResponse
		}

		if err := json.Unmarshal(raw, &text); err != nil {
			return nil, ErrInvalidResponse
		}
	}

	if len(text) == 0 ||
		len(text) > 19 {
		return nil, ErrInvalidResponse
	}

	if len(text) > 1 && text[0] == '0' {
		return nil, ErrInvalidResponse
	}

	for index := 0; index < len(text); index++ {
		if text[index] < '0' ||
			text[index] > '9' {
			return nil, ErrInvalidResponse
		}
	}

	value, err := strconv.ParseInt(
		text,
		10,
		64,
	)

	if err != nil {
		return nil, ErrInvalidResponse
	}

	return &value, nil
}

// decodeSharedStorage accepts Proxmox's integer
// storage sharing flag.
//
// JSON boolean representations are also accepted
// for compatibility with equivalent API encodings.
func decodeSharedStorage(
	raw json.RawMessage,
) (*bool, error) {
	if absentJSON(raw) {
		return nil, nil
	}

	var shared bool

	switch string(bytes.TrimSpace(raw)) {
	case "0", "false":
		shared = false

	case "1", "true":
		shared = true

	default:
		return nil, ErrInvalidResponse
	}

	return &shared, nil
}

func decodeVersion(
	body []byte,
) (VersionInfo, error) {
	data, err := decodeEnvelope(body)

	if err != nil {
		return VersionInfo{}, err
	}

	fields, err := decodeObject(data)

	if err != nil {
		return VersionInfo{}, err
	}

	version, err := decodeText(
		fields["version"],
		maxVersionFieldBytes,
		true,
	)

	if err != nil {
		return VersionInfo{}, err
	}

	release, err := decodeText(
		fields["release"],
		maxVersionFieldBytes,
		false,
	)

	if err != nil {
		return VersionInfo{}, err
	}

	repoID, err := decodeText(
		fields["repoid"],
		maxVersionFieldBytes,
		false,
	)

	if err != nil {
		return VersionInfo{}, err
	}

	return VersionInfo{
		Version: version,
		Release: release,
		RepoID:  repoID,
	}, nil
}

func supportedResourceType(
	kind ResourceType,
) bool {
	switch kind {
	case ResourceTypeNode,
		ResourceTypeQEMU,
		ResourceTypeLXC,
		ResourceTypeStorage:

		return true

	default:
		return false
	}
}

// validResourceSegment validates one component
// of a Proxmox resource identity.
func validResourceSegment(value string) bool {
	return connectors.ValidExternalResourceID(value) &&
		!strings.Contains(value, "/")
}

// validateResourceIdentity checks that the
// resource ID agrees with its declared kind
// and associated identity fields.
//
// Placement is intentionally not part of the
// guest identity.
func validateResourceIdentity(
	resource ClusterResource,
) error {
	if !connectors.ValidExternalResourceID(
		resource.ID,
	) {
		return ErrInvalidResponse
	}

	if resource.Node != "" &&
		!validResourceSegment(resource.Node) {
		return ErrInvalidResponse
	}

	parts := strings.Split(resource.ID, "/")

	switch resource.Type {
	case ResourceTypeNode:
		if len(parts) != 2 ||
			parts[0] != "node" {
			return ErrInvalidResponse
		}

		if resource.Node != "" &&
			resource.Node != parts[1] {
			return ErrInvalidResponse
		}

	case ResourceTypeQEMU, ResourceTypeLXC:
		if len(parts) != 2 ||
			parts[0] != string(resource.Type) ||
			resource.VMID == nil {
			return ErrInvalidResponse
		}

		vmID := *resource.VMID

		if vmID < 100 ||
			vmID > maxProxmoxVMID ||
			parts[1] != strconv.FormatInt(vmID, 10) {
			return ErrInvalidResponse
		}

	case ResourceTypeStorage:
		if len(parts) != 3 ||
			parts[0] != "storage" ||
			resource.Node != parts[1] ||
			resource.Storage != parts[2] ||
			!validResourceSegment(resource.Storage) {
			return ErrInvalidResponse
		}

	default:
		return ErrInvalidResponse
	}

	return nil
}

// decodeClusterResource returns the typed resource
// and whether its kind is supported.
//
// Unsupported kinds still require valid basic
// identity and type fields.
func decodeClusterResource(
	raw []byte,
) (ClusterResource, bool, error) {
	fields, err := decodeObject(raw)

	if err != nil {
		return ClusterResource{}, false, err
	}

	id, err := decodeText(
		fields["id"],
		connectors.MaxResourceIDBytes,
		true,
	)

	if err != nil {
		return ClusterResource{}, false, err
	}

	kind, err := decodeText(
		fields["type"],
		maxResourceTypeBytes,
		true,
	)

	if err != nil ||
		!validIdentifier(kind, maxResourceTypeBytes) {
		return ClusterResource{},
			false,
			ErrInvalidResponse
	}

	resource := ClusterResource{
		ID:   id,
		Type: ResourceType(kind),
	}

	if !supportedResourceType(resource.Type) {
		return ClusterResource{}, false, nil
	}

	textFields := []struct {
		key     string
		target  *string
		maximum int
	}{
		{"node", &resource.Node, connectors.MaxResourceIDBytes},
		{"name", &resource.Name, connectors.MaxResourceNameBytes},
		{"storage", &resource.Storage, connectors.MaxResourceIDBytes},
		{"status", &resource.Status, maxResourceStatusBytes},
	}

	for _, field := range textFields {
		value, err := decodeText(
			fields[field.key],
			field.maximum,
			false,
		)

		if err != nil {
			return ClusterResource{}, false, err
		}

		*field.target = value
	}

	resource.VMID, err = decodeOptionalInteger(
		fields["vmid"],
		false,
	)

	if err != nil {
		return ClusterResource{}, false, err
	}

	if err := validateResourceIdentity(resource); err != nil {
		return ClusterResource{}, false, err
	}

	resource.CPU, err = decodeOptionalNumber(
		fields["cpu"],
	)

	if err != nil {
		return ClusterResource{}, false, err
	}

	resource.MaxCPU, err = decodeOptionalNumber(
		fields["maxcpu"],
	)

	if err != nil {
		return ClusterResource{}, false, err
	}

	integerFields := []struct {
		key         string
		target      **int64
		allowString bool
	}{
		{"mem", &resource.MemoryBytes, true},
		{"maxmem", &resource.MaxMemoryBytes, true},
		{"disk", &resource.DiskBytes, true},
		{"maxdisk", &resource.MaxDiskBytes, true},
		{"uptime", &resource.UptimeSeconds, false},
	}

	for _, field := range integerFields {
		value, err := decodeOptionalInteger(
			fields[field.key],
			field.allowString,
		)

		if err != nil {
			return ClusterResource{}, false, err
		}

		*field.target = value
	}

	resource.Shared, err = decodeSharedStorage(
		fields["shared"],
	)

	if err != nil {
		return ClusterResource{}, false, err
	}

	return resource, true, nil
}

// decodeClusterResources validates one complete
// resource response.
//
// Unsupported kinds count toward the total
// response row budget.
//
// No partial observation is returned following
// malformed data, resource limits, or cancellation.
func decodeClusterResources(
	ctx context.Context,
	body []byte,
) (ClusterResourcesResponse, error) {
	if err := ctx.Err(); err != nil {
		return ClusterResourcesResponse{}, err
	}

	data, err := decodeEnvelope(body)

	if err != nil {
		return ClusterResourcesResponse{}, err
	}

	decoder := json.NewDecoder(
		bytes.NewReader(data),
	)

	first, err := decoder.Token()

	if err != nil ||
		first != json.Delim('[') {
		return ClusterResourcesResponse{},
			ErrInvalidResponse
	}

	result := ClusterResourcesResponse{
		Resources: make([]ClusterResource, 0),
	}

	seen := make(map[string]struct{})

	rows := 0

	for decoder.More() {
		if err := ctx.Err(); err != nil {
			return ClusterResourcesResponse{}, err
		}

		if rows >= MaxClusterResourceRows {
			return ClusterResourcesResponse{},
				ErrResourceLimit
		}

		rows++

		var raw json.RawMessage

		if err := decoder.Decode(&raw); err != nil {
			return ClusterResourcesResponse{},
				ErrInvalidResponse
		}

		resource, supported, err :=
			decodeClusterResource(raw)

		if err != nil {
			return ClusterResourcesResponse{}, err
		}

		if !supported {
			result.UnsupportedResourceCount++

			continue
		}

		if len(result.Resources) >=
			connectors.MaxResourcesPerCollection {
			return ClusterResourcesResponse{},
				ErrResourceLimit
		}

		if _, exists := seen[resource.ID]; exists {
			return ClusterResourcesResponse{},
				ErrInvalidResponse
		}

		seen[resource.ID] = struct{}{}

		result.Resources = append(
			result.Resources,
			resource,
		)
	}

	last, err := decoder.Token()

	if err != nil ||
		last != json.Delim(']') ||
		!decoderAtEnd(decoder) {
		return ClusterResourcesResponse{},
			ErrInvalidResponse
	}

	if err := ctx.Err(); err != nil {
		return ClusterResourcesResponse{}, err
	}

	return result, nil
}
