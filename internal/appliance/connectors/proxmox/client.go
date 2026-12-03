package proxmox

import (
	"context"
	"errors"
	"net/http"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/outbound"
)

const (
	versionPath = "/api2/json/version"

	clusterResourcesPath = "/api2/json/cluster/resources"
)

var (
	ErrClientUnavailable = errors.New(
		"Proxmox API client unavailable",
	)

	ErrUnsupportedEndpoint = errors.New(
		"unsupported Proxmox API endpoint",
	)

	ErrInvalidResponse = errors.New(
		"invalid Proxmox API response",
	)
)

// Client implements read-only Proxmox API operations
// against one protected connector destination.
//
// The client does not retain API credentials.
//
// The zero value is unavailable.
type Client struct {
	// Production uses the protected connector
	// HTTPS client. The private function field
	// permits controlled API regression tests.
	getHTTPS func(
		context.Context,
		string,
		string,
	) (connectors.HTTPSResponse, error)
}

// NewClient constructs a Proxmox API client using
// the shared protected HTTPS implementation.
//
// Construction does not initiate a network request
// or establish remote authentication.
func NewClient(
	cfg connectors.ConnectorConfig,
	policy outbound.DestinationPolicy,
	trust connectors.CertificateTrust,
) (*Client, error) {
	if cfg.Type != connectors.TypeProxmox {
		return nil,
			connectors.ErrInvalidConnectorConfig
	}

	https, err := connectors.NewHTTPSClient(
		cfg,
		policy,
		trust,
	)

	if err != nil {
		return nil, err
	}

	return &Client{
		getHTTPS: https.Get,
	}, nil
}

// getVersion retrieves the bounded version response.
//
// Typed response decoding is implemented separately.
func (client *Client) getVersion(
	ctx context.Context,
	credential Credential,
) ([]byte, error) {
	return client.get(
		ctx,
		versionPath,
		credential,
	)
}

// getClusterResources retrieves the bounded cluster
// resource response without applying resource filters.
func (client *Client) getClusterResources(
	ctx context.Context,
	credential Credential,
) ([]byte, error) {
	return client.get(
		ctx,
		clusterResourcesPath,
		credential,
	)
}

// approvedEndpoint restricts API access to explicitly
// implemented read-only operations.
//
// No administrator-provided paths or external response
// values may expand this endpoint allowlist.
func approvedEndpoint(path string) bool {
	switch path {
	case versionPath,
		clusterResourcesPath:

		return true

	default:
		return false
	}
}

// get performs one approved Proxmox API request.
//
// The returned body is an internal transport
// representation, not a validated resource snapshot.
//
// Raw upstream diagnostics and unsuccessful response
// bodies are never returned.
func (client *Client) get(
	ctx context.Context,
	path string,
	credential Credential,
) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if client == nil ||
		client.getHTTPS == nil {
		return nil, ErrClientUnavailable
	}

	if !approvedEndpoint(path) {
		return nil, ErrUnsupportedEndpoint
	}

	authorization, err :=
		credential.authorizationValue()

	if err != nil {
		return nil, ErrInvalidCredential
	}

	response, err := client.getHTTPS(
		ctx,
		path,
		authorization,
	)

	// Parent cancellation or timeout takes
	// precedence over a completed response.
	if contextErr := ctx.Err(); contextErr != nil {
		return nil, contextErr
	}

	if err != nil {
		return nil, sanitizeRequestError(err)
	}

	status := response.StatusCode

	if status < 100 || status > 599 {
		return nil, ErrInvalidResponse
	}

	// The initial approved Proxmox GET
	// operations require HTTP 200.
	switch status {
	case http.StatusOK:

	case http.StatusUnauthorized:
		return nil, &RequestError{
			classification: connectors.CollectionAuthenticationFailed,

			status: status,
		}

	case http.StatusForbidden:
		return nil, &RequestError{
			classification: connectors.CollectionAuthorizationDenied,

			status: status,
		}

	default:
		return nil, &RequestError{
			classification: connectors.CollectionHTTPStatusFailure,

			status: status,
		}
	}

	// Retain defense-in-depth bounds at the
	// platform-specific client boundary.
	if len(response.Body) >
		connectors.MaxHTTPSResponseBodyBytes {
		return nil, &RequestError{
			classification: connectors.CollectionResourceLimit,
		}
	}

	if len(response.Body) == 0 {
		return nil, ErrInvalidResponse
	}

	return response.Body, nil
}

// Version retrieves and validates the Proxmox
// API server version representation.
func (client *Client) Version(
	ctx context.Context,
	credential Credential,
) (VersionInfo, error) {
	body, err := client.getVersion(
		ctx,
		credential,
	)

	if err != nil {
		return VersionInfo{}, err
	}

	result, err := decodeVersion(body)

	if contextErr := ctx.Err(); contextErr != nil {
		return VersionInfo{}, contextErr
	}

	if err != nil {
		return VersionInfo{}, err
	}

	return result, nil
}

// ClusterResources retrieves and validates
// the supported resources visible to the
// configured Proxmox API token.
func (client *Client) ClusterResources(
	ctx context.Context,
	credential Credential,
) (ClusterResourcesResponse, error) {
	body, err := client.getClusterResources(
		ctx,
		credential,
	)

	if err != nil {
		return ClusterResourcesResponse{}, err
	}

	result, err := decodeClusterResources(
		ctx,
		body,
	)

	if contextErr := ctx.Err(); contextErr != nil {
		return ClusterResourcesResponse{}, contextErr
	}

	if err != nil {
		return ClusterResourcesResponse{}, err
	}

	return result, nil
}
