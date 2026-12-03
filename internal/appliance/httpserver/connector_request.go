package httpserver

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/connectors/proxmox"
)

const maxConnectorConfigRequestBytes = maxMonitoringRequestBytes

var (
	errInvalidConnectorRequest = errors.New(
		"invalid connector request",
	)

	errConnectorRequestTooLarge = errors.New(
		"connector request too large",
	)

	errUnsupportedConnectorMediaType = errors.New(
		"unsupported connector media type",
	)
)

type connectorConfigRequest struct {
	config           connectors.ConnectorConfig
	expectedRevision int64
}

// connectorRequestError translates shared JSON
// request validation failures into connector-specific
// errors without exposing internal diagnostics.
func connectorRequestError(err error) error {
	switch {
	case err == nil:
		return nil

	case errors.Is(err, errMonitoringRequestTooLarge):
		return errConnectorRequestTooLarge

	case errors.Is(err, errUnsupportedMonitoringMediaType):
		return errUnsupportedConnectorMediaType

	default:
		return errInvalidConnectorRequest
	}
}

// connectorConfigFieldNames defines the complete
// ordinary connector configuration request contract.
//
// Credential lifecycle and enabled-state fields
// are deliberately excluded.
func connectorConfigFieldNames(update bool) []string {
	fields := []string{
		"name",
		"type",
		"address",
		"port",
		"server_name",
		"interval_seconds",
		"timeout_seconds",
	}

	if update {
		fields = append(
			fields,
			"expected_revision",
		)
	}

	return fields
}

// parseConnectorConfigFields interprets validated
// JSON object fields as complete connector
// configuration.
//
// Numeric bounds are enforced before converting
// values into narrower integer or duration types.
//
// The connector model remains authoritative for
// configuration validation.
func parseConnectorConfigFields(
	fields map[string]json.RawMessage,
	update bool,
) (connectorConfigRequest, error) {
	values := make(map[string]string, 4)

	for _, name := range []string{
		"name",
		"type",
		"address",
		"server_name",
	} {
		value, err := decodeMonitoringString(
			fields[name],
		)
		if err != nil {
			return connectorConfigRequest{},
				errInvalidConnectorRequest
		}

		values[name] = value
	}

	address, err := netip.ParseAddr(
		values["address"],
	)

	if err != nil ||
		!address.Is4() ||
		address.String() != values["address"] {
		return connectorConfigRequest{},
			errInvalidConnectorRequest
	}

	port, err := decodeMonitoringInteger(
		fields["port"],
		65535,
	)
	if err != nil {
		return connectorConfigRequest{},
			errInvalidConnectorRequest
	}

	interval, err := decodeMonitoringInteger(
		fields["interval_seconds"],
		86400,
	)
	if err != nil {
		return connectorConfigRequest{},
			errInvalidConnectorRequest
	}

	timeout, err := decodeMonitoringInteger(
		fields["timeout_seconds"],
		30,
	)
	if err != nil {
		return connectorConfigRequest{},
			errInvalidConnectorRequest
	}

	cfg := connectors.ConnectorConfig{
		Name:       values["name"],
		Type:       connectors.ConnectorType(values["type"]),
		Address:    address,
		Port:       uint16(port),
		ServerName: values["server_name"],

		Interval: time.Duration(interval) * time.Second,
		Timeout:  time.Duration(timeout) * time.Second,

		Enabled: false,
	}

	if err := cfg.Validate(); err != nil {
		return connectorConfigRequest{},
			errInvalidConnectorRequest
	}

	result := connectorConfigRequest{
		config: cfg,
	}

	if update {
		revision, err := decodeMonitoringString(
			fields["expected_revision"],
		)
		if err != nil {
			return connectorConfigRequest{},
				errInvalidConnectorRequest
		}

		value, valid := parseMonitoringPositiveInt64(
			revision,
		)

		if !valid {
			return connectorConfigRequest{},
				errInvalidConnectorRequest
		}

		result.expectedRevision = value
	}

	return result, nil
}

// parseConnectorConfigRequest accepts exactly one
// complete connector configuration object.
//
// Unknown, duplicate, missing, escaped field names,
// and null values are rejected.
func parseConnectorConfigRequest(
	payload []byte,
	update bool,
) (connectorConfigRequest, error) {
	fields, err := parseMonitoringMutationObject(
		payload,
		connectorConfigFieldNames(update),
	)
	if err != nil {
		return connectorConfigRequest{},
			connectorRequestError(err)
	}

	defer func() {
		for _, raw := range fields {
			clear(raw)
		}
	}()

	return parseConnectorConfigFields(
		fields,
		update,
	)
}

// decodeConnectorConfigRequest enforces the
// HTTP request boundary before interpreting
// configuration fields.
func decodeConnectorConfigRequest(
	w http.ResponseWriter,
	r *http.Request,
	update bool,
) (connectorConfigRequest, error) {
	payload, err := readMonitoringMutationBody(
		w,
		r,
	)
	if err != nil {
		return connectorConfigRequest{},
			connectorRequestError(err)
	}

	defer clear(payload)

	return parseConnectorConfigRequest(
		payload,
		update,
	)
}

// parseConnectorRevisionRequest accepts exactly
// one canonical positive revision string.
func parseConnectorRevisionRequest(
	payload []byte,
) (int64, error) {
	revision, err := parseMonitoringRevisionRequest(
		payload,
	)
	if err != nil {
		return 0, connectorRequestError(err)
	}

	return revision, nil
}

// decodeConnectorRevisionRequest applies the
// bounded JSON request contract to connector
// enablement and disablement operations.
func decodeConnectorRevisionRequest(
	w http.ResponseWriter,
	r *http.Request,
) (int64, error) {
	payload, err := readMonitoringMutationBody(
		w,
		r,
	)
	if err != nil {
		return 0, connectorRequestError(err)
	}

	defer clear(payload)

	return parseConnectorRevisionRequest(payload)
}

// decodeConnectorDeleteRequest accepts a single
// canonical expected revision query parameter
// and requires an empty request body.
//
// Percent-encoded aliases and alternate revision
// representations are deliberately rejected.
func decodeConnectorDeleteRequest(
	r *http.Request,
) (int64, error) {
	revision, err := decodeMonitoringDeleteRequest(r)
	if err != nil {
		return 0, connectorRequestError(err)
	}

	expectedQuery := "expected_revision=" +
		strconv.FormatInt(revision, 10)

	if r.URL.RawQuery != expectedQuery {
		return 0, errInvalidConnectorRequest
	}

	return revision, nil
}

// Allow the maximum supported certificate bundle
// to be represented using JSON Unicode escapes.
//
// Ordinary connector configuration requests retain
// their independent, smaller request body limit.
const maxConnectorCredentialRequestBytes = 6*connectors.MaxTrustBundleBytes +
	maxConnectorConfigRequestBytes

// connectorCredentialRequest owns encoded plaintext
// credentials until the administrative operation
// completes.
//
// It must never be logged or serialized.
type connectorCredentialRequest struct {
	config           connectors.ConnectorConfig
	expectedRevision int64

	trust     connectors.CertificateTrustConfig
	plaintext []byte
}

// Format prevents ordinary formatted output from
// exposing credential request contents.
func (r connectorCredentialRequest) Format(
	state fmt.State,
	verb rune,
) {
	_, _ = io.WriteString(
		state,
		"[redacted connector credential request]",
	)
}

// MarshalJSON prevents accidental serialization
// of credential-bearing request objects.
func (r connectorCredentialRequest) MarshalJSON() ([]byte, error) {
	return nil, errInvalidConnectorRequest
}

// clearSensitiveData releases mutable credential
// and certificate bundle buffers owned by this request.
func (r *connectorCredentialRequest) clearSensitiveData() {
	if r == nil {
		return
	}

	clear(r.plaintext)
	clear(r.trust.CABundle)

	r.plaintext = nil
	r.trust.CABundle = nil
}

// parseConnectorCredentialRequest validates a
// complete credential provisioning or replacement
// request.
//
// Credential material is encoded using the native
// Proxmox credential contract.
func parseConnectorCredentialRequest(
	payload []byte,
) (connectorCredentialRequest, error) {
	required := append(
		connectorConfigFieldNames(true),
		"token_id",
		"token_secret",
		"trust_mode",
		"ca_bundle",
	)

	fields, err := parseBoundedMutationObject(
		payload,
		required,
		maxConnectorCredentialRequestBytes,
	)
	if err != nil {
		return connectorCredentialRequest{},
			connectorRequestError(err)
	}

	defer clearMutationObjectFields(fields)

	configuration, err := parseConnectorConfigFields(
		fields,
		true,
	)
	if err != nil {
		return connectorCredentialRequest{}, err
	}

	tokenID, err := decodeMonitoringString(
		fields["token_id"],
	)
	if err != nil {
		return connectorCredentialRequest{},
			errInvalidConnectorRequest
	}

	tokenSecret, err := decodeMonitoringString(
		fields["token_secret"],
	)
	if err != nil {
		return connectorCredentialRequest{},
			errInvalidConnectorRequest
	}

	trustMode, err := decodeMonitoringString(
		fields["trust_mode"],
	)
	if err != nil {
		return connectorCredentialRequest{},
			errInvalidConnectorRequest
	}

	bundle, err := decodeMonitoringString(
		fields["ca_bundle"],
	)
	if err != nil {
		return connectorCredentialRequest{},
			errInvalidConnectorRequest
	}

	if len(bundle) > connectors.MaxTrustBundleBytes {
		return connectorCredentialRequest{},
			errInvalidConnectorRequest
	}

	result := connectorCredentialRequest{
		config:           configuration.config,
		expectedRevision: configuration.expectedRevision,

		trust: connectors.CertificateTrustConfig{
			Mode: connectors.CertificateTrustMode(
				trustMode,
			),

			CABundle: []byte(bundle),
		},
	}

	success := false

	defer func() {
		if !success {
			result.clearSensitiveData()
		}
	}()

	// Reuse the existing certificate trust
	// validation contract.
	if err := result.trust.Validate(); err != nil {
		return connectorCredentialRequest{},
			errInvalidConnectorRequest
	}

	credential, err := proxmox.NewCredential(
		tokenID,
		tokenSecret,
	)
	if err != nil {
		return connectorCredentialRequest{},
			errInvalidConnectorRequest
	}

	result.plaintext, err =
		proxmox.EncodeCredential(credential)

	if err != nil {
		return connectorCredentialRequest{},
			errInvalidConnectorRequest
	}

	success = true

	return result, nil
}

// decodeConnectorCredentialRequest enforces the
// bounded HTTP request contract before interpreting
// secret-bearing credential fields.
func decodeConnectorCredentialRequest(
	w http.ResponseWriter,
	r *http.Request,
) (connectorCredentialRequest, error) {
	payload, err := readBoundedMutationBody(
		w,
		r,
		maxConnectorCredentialRequestBytes,
	)
	if err != nil {
		return connectorCredentialRequest{},
			connectorRequestError(err)
	}

	defer clear(payload)

	return parseConnectorCredentialRequest(
		payload,
	)
}
