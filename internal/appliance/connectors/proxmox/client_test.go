package proxmox

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"strings"
	"testing"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/outbound"
)

func testProxmoxClientConfig() connectors.ConnectorConfig {
	cfg := connectors.DefaultConnectorConfig(
		connectors.TypeProxmox,
	)

	cfg.Name = "Test Proxmox"

	cfg.Address = netip.MustParseAddr(
		"192.168.1.20",
	)

	cfg.ServerName = "pve01.home.arpa"

	cfg.Enabled = true

	return cfg
}

func TestClientConstruction(t *testing.T) {
	client, err := NewClient(
		testProxmoxClientConfig(),
		outbound.DestinationPolicy{},
		connectors.NewSystemCertificateTrust(),
	)

	if err != nil ||
		client == nil ||
		client.getHTTPS == nil {
		t.Fatal("valid Proxmox client construction failed")
	}
}

func TestClientRejectsInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*connectors.ConnectorConfig)
	}{
		{
			"unsupported connector type",
			func(cfg *connectors.ConnectorConfig) {
				cfg.Type = "unsupported"
			},
		},
		{
			"invalid port",
			func(cfg *connectors.ConnectorConfig) {
				cfg.Port = 0
			},
		},
		{
			"disabled connector",
			func(cfg *connectors.ConnectorConfig) {
				cfg.Enabled = false
			},
		},
		{
			"public address",
			func(cfg *connectors.ConnectorConfig) {
				cfg.Address = netip.MustParseAddr(
					"8.8.8.8",
				)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := testProxmoxClientConfig()

			tt.mutate(&cfg)

			client, err := NewClient(
				cfg,
				outbound.DestinationPolicy{},
				connectors.NewSystemCertificateTrust(),
			)

			if client != nil || err == nil {
				t.Fatal("invalid client configuration accepted")
			}
		})
	}
}

func TestClientRejectsUnavailableTrust(t *testing.T) {
	client, err := NewClient(
		testProxmoxClientConfig(),
		outbound.DestinationPolicy{},
		connectors.CertificateTrust{},
	)

	if client != nil ||
		!errors.Is(
			err,
			connectors.ErrCertificateTrustUnavailable,
		) {
		t.Fatal("unavailable certificate trust accepted")
	}
}

func TestClientProductionPolicyDenial(t *testing.T) {
	client, err := NewClient(
		testProxmoxClientConfig(),
		outbound.DestinationPolicy{},
		connectors.NewSystemCertificateTrust(),
	)

	if err != nil {
		t.Fatal(err)
	}

	// Exercise the production protected HTTPS
	// client with a default-deny destination policy.
	body, err := client.getVersion(
		context.Background(),
		testCredential(t),
	)

	if body != nil || err == nil {
		t.Fatal("empty destination policy permitted request")
	}

	classification, classifyErr := ClassifyError(err)

	if classifyErr != nil ||
		classification != connectors.CollectionPolicyDenied {
		t.Fatal("destination denial was incorrectly classified")
	}
}

func TestClientZeroValue(t *testing.T) {
	var zero Client

	for _, client := range []*Client{
		nil,
		&zero,
	} {
		body, err := client.getVersion(
			context.Background(),
			testCredential(t),
		)

		if body != nil ||
			!errors.Is(err, ErrClientUnavailable) {
			t.Fatal("uninitialized client accepted request")
		}
	}
}

func TestClientVersionRequest(t *testing.T) {
	const expectedBody = `{"data":{"version":"9.0.1","release":"9.0","repoid":"synthetic"}}`

	calls := 0

	client := &Client{
		getHTTPS: func(
			ctx context.Context,
			path string,
			authorization string,
		) (connectors.HTTPSResponse, error) {
			calls++

			if path != "/api2/json/version" {
				t.Fatal("incorrect version endpoint")
			}

			expectedAuthorization :=
				"PVEAPIToken=" +
					testTokenID +
					"=" +
					testTokenSecret

			if authorization != expectedAuthorization {
				t.Fatal("incorrect request authorization")
			}

			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(expectedBody),
			}, nil
		},
	}

	body, err := client.getVersion(
		context.Background(),
		testCredential(t),
	)

	if err != nil {
		t.Fatal(err)
	}

	if calls != 1 ||
		string(body) != expectedBody {
		t.Fatal("incorrect version response")
	}
}

func TestClientClusterResourcesRequest(t *testing.T) {
	const expectedBody = `{"data":[]}`

	calls := 0

	client := &Client{
		getHTTPS: func(
			_ context.Context,
			path string,
			authorization string,
		) (connectors.HTTPSResponse, error) {
			calls++

			if path != "/api2/json/cluster/resources" {
				t.Fatal("incorrect cluster resource endpoint")
			}

			if authorization !=
				"PVEAPIToken="+testTokenID+"="+testTokenSecret {
				t.Fatal("incorrect request authorization")
			}

			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(expectedBody),
			}, nil
		},
	}

	body, err := client.getClusterResources(
		context.Background(),
		testCredential(t),
	)

	if err != nil {
		t.Fatal(err)
	}

	if calls != 1 ||
		string(body) != expectedBody {
		t.Fatal("incorrect cluster resource response")
	}
}

func TestClientRejectsUnsupportedEndpoints(t *testing.T) {
	client := &Client{
		getHTTPS: func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			t.Fatal("unsupported endpoint reached transport")

			return connectors.HTTPSResponse{}, nil
		},
	}

	paths := []string{
		"",
		"/api2/json",
		"/api2/json/nodes",
		"/api2/json/cluster/status",
		"/api2/json/access/ticket",
		"/api2/json/nodes/pve01/qemu/100/status/start",
		"/api2/json/cluster/resources?type=vm",
		"/api2/json/version/",
		"/api2/json/../version",
		"/api2/json//version",
		"https://example.com/api2/json/version",
		"//example.com/api2/json/version",
	}

	for index, path := range paths {
		t.Run(fmt.Sprint(index), func(t *testing.T) {
			body, err := client.get(
				context.Background(),
				path,
				testCredential(t),
			)

			if body != nil ||
				!errors.Is(err, ErrUnsupportedEndpoint) {
				t.Fatal("unsupported API endpoint accepted")
			}
		})
	}
}

func TestClientRejectsInvalidCredentialBeforeRequest(
	t *testing.T,
) {
	client := &Client{
		getHTTPS: func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			t.Fatal("invalid credential reached transport")

			return connectors.HTTPSResponse{}, nil
		},
	}

	body, err := client.getVersion(
		context.Background(),
		Credential{},
	)

	if body != nil ||
		!errors.Is(err, ErrInvalidCredential) {
		t.Fatal("invalid credential accepted")
	}
}

func TestClientHTTPFailureClassification(t *testing.T) {
	tests := []struct {
		status int
		want   connectors.CollectionClassification
	}{
		{
			401,
			connectors.CollectionAuthenticationFailed,
		},
		{
			403,
			connectors.CollectionAuthorizationDenied,
		},
		{
			201,
			connectors.CollectionHTTPStatusFailure,
		},
		{
			204,
			connectors.CollectionHTTPStatusFailure,
		},
		{
			301,
			connectors.CollectionHTTPStatusFailure,
		},
		{
			302,
			connectors.CollectionHTTPStatusFailure,
		},
		{
			400,
			connectors.CollectionHTTPStatusFailure,
		},
		{
			404,
			connectors.CollectionHTTPStatusFailure,
		},
		{
			429,
			connectors.CollectionHTTPStatusFailure,
		},
		{
			500,
			connectors.CollectionHTTPStatusFailure,
		},
		{
			502,
			connectors.CollectionHTTPStatusFailure,
		},
		{
			503,
			connectors.CollectionHTTPStatusFailure,
		},
	}

	for _, tt := range tests {
		t.Run(fmt.Sprint(tt.status), func(t *testing.T) {
			calls := 0

			client := &Client{
				getHTTPS: func(
					context.Context,
					string,
					string,
				) (connectors.HTTPSResponse, error) {
					calls++

					return connectors.HTTPSResponse{
						StatusCode: tt.status,

						Body: []byte(
							"synthetic-sensitive-upstream-data",
						),
					}, nil
				},
			}

			body, err := client.getVersion(
				context.Background(),
				testCredential(t),
			)

			if body != nil || err == nil {
				t.Fatal("unsuccessful HTTP response accepted")
			}

			if calls != 1 {
				t.Fatal("unsuccessful request was retried")
			}

			classification, classifyErr :=
				ClassifyError(err)

			if classifyErr != nil ||
				classification != tt.want {
				t.Fatalf(
					"expected %s, got %s",
					tt.want,
					classification,
				)
			}

			var failure *RequestError

			if !errors.As(err, &failure) ||
				failure.HTTPStatus() != tt.status {
				t.Fatal("HTTP failure status was not preserved")
			}

			if strings.Contains(
				err.Error(),
				"synthetic-sensitive",
			) {
				t.Fatal("upstream diagnostic exposed")
			}
		})
	}
}

func TestClientRejectsInvalidResponseStatus(t *testing.T) {
	for _, status := range []int{
		-1,
		0,
		99,
		600,
		999,
	} {
		client := &Client{
			getHTTPS: func(
				context.Context,
				string,
				string,
			) (connectors.HTTPSResponse, error) {
				return connectors.HTTPSResponse{
					StatusCode: status,
					Body:       []byte(`{"data":[]}`),
				}, nil
			},
		}

		body, err := client.getClusterResources(
			context.Background(),
			testCredential(t),
		)

		if body != nil ||
			!errors.Is(err, ErrInvalidResponse) {
			t.Fatal("invalid HTTP status accepted")
		}
	}
}

func TestClientRejectsEmptyResponse(t *testing.T) {
	for _, responseBody := range [][]byte{
		nil,
		{},
	} {
		client := &Client{
			getHTTPS: func(
				context.Context,
				string,
				string,
			) (connectors.HTTPSResponse, error) {
				return connectors.HTTPSResponse{
					StatusCode: http.StatusOK,
					Body:       responseBody,
				}, nil
			},
		}

		body, err := client.getVersion(
			context.Background(),
			testCredential(t),
		)

		if body != nil ||
			!errors.Is(err, ErrInvalidResponse) {
			t.Fatal("empty successful response accepted")
		}
	}
}

func TestClientRejectsOversizedResponse(t *testing.T) {
	client := &Client{
		getHTTPS: func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,

				Body: make(
					[]byte,
					connectors.MaxHTTPSResponseBodyBytes+1,
				),
			}, nil
		},
	}

	body, err := client.getClusterResources(
		context.Background(),
		testCredential(t),
	)

	if body != nil || err == nil {
		t.Fatal("oversized response accepted")
	}

	classification, classifyErr := ClassifyError(err)

	if classifyErr != nil ||
		classification != connectors.CollectionResourceLimit {
		t.Fatal("response limit incorrectly classified")
	}
}

func TestClientCanceledBeforeRequest(t *testing.T) {
	client := &Client{
		getHTTPS: func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			t.Fatal("canceled request reached transport")

			return connectors.HTTPSResponse{}, nil
		},
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	body, err := client.getVersion(
		ctx,
		testCredential(t),
	)

	if body != nil ||
		!errors.Is(err, context.Canceled) {
		t.Fatal("request cancellation was not respected")
	}
}

func TestClientCancellationDiscardsResponse(t *testing.T) {
	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	defer cancel()

	client := &Client{
		getHTTPS: func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			cancel()

			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(`{"data":[]}`),
			}, nil
		},
	}

	body, err := client.getClusterResources(
		ctx,
		testCredential(t),
	)

	if body != nil ||
		!errors.Is(err, context.Canceled) {
		t.Fatal("canceled request returned response data")
	}
}

func TestClientTransportFailureDoesNotRetry(t *testing.T) {
	calls := 0

	client := &Client{
		getHTTPS: func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			calls++

			return connectors.HTTPSResponse{},
				outbound.ErrDialRefused
		},
	}

	body, err := client.getVersion(
		context.Background(),
		testCredential(t),
	)

	if body != nil || err == nil || calls != 1 {
		t.Fatal("failed transport request was retried or accepted")
	}

	classification, classifyErr := ClassifyError(err)

	if classifyErr != nil ||
		classification != connectors.CollectionNetworkFailure {
		t.Fatal("transport failure incorrectly classified")
	}
}

func TestClientTransportErrorSanitization(t *testing.T) {
	client := &Client{
		getHTTPS: func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			return connectors.HTTPSResponse{},
				fmt.Errorf(
					"synthetic-sensitive-credential: %w",
					outbound.ErrDialNetworkFailure,
				)
		},
	}

	body, err := client.getVersion(
		context.Background(),
		testCredential(t),
	)

	if body != nil || err == nil {
		t.Fatal("transport failure accepted")
	}

	if strings.Contains(
		err.Error(),
		"synthetic-sensitive-credential",
	) {
		t.Fatal("raw transport diagnostic exposed")
	}

	classification, classifyErr := ClassifyError(err)

	if classifyErr != nil ||
		classification != connectors.CollectionNetworkFailure {
		t.Fatal("sanitization lost failure classification")
	}
}
func TestClientTypedVersion(t *testing.T) {
	client := &Client{
		getHTTPS: func(
			_ context.Context,
			path string,
			authorization string,
		) (connectors.HTTPSResponse, error) {
			if path != versionPath {
				t.Fatal("unexpected version endpoint")
			}

			if authorization !=
				"PVEAPIToken="+testTokenID+"="+testTokenSecret {
				t.Fatal("incorrect authorization")
			}

			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,
				Body: []byte(
					`{"data":{"version":"9.0.1","release":"9.0"}}`,
				),
			}, nil
		},
	}

	version, err := client.Version(
		context.Background(),
		testCredential(t),
	)

	if err != nil {
		t.Fatal(err)
	}

	if version.Version != "9.0.1" ||
		version.Release != "9.0" {
		t.Fatal("incorrect typed version response")
	}
}

func TestClientTypedClusterResources(t *testing.T) {
	client := &Client{
		getHTTPS: func(
			_ context.Context,
			path string,
			authorization string,
		) (connectors.HTTPSResponse, error) {
			if path != clusterResourcesPath {
				t.Fatal("unexpected resource endpoint")
			}

			if authorization !=
				"PVEAPIToken="+testTokenID+"="+testTokenSecret {
				t.Fatal("incorrect authorization")
			}

			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,

				Body: []byte(
					testClusterResourcesJSON,
				),
			}, nil
		},
	}

	result, err := client.ClusterResources(
		context.Background(),
		testCredential(t),
	)

	if err != nil {
		t.Fatal(err)
	}

	if len(result.Resources) != 4 ||
		result.UnsupportedResourceCount != 2 {
		t.Fatal("incorrect typed resource response")
	}
}

func TestClientTypedResponseValidationFailure(t *testing.T) {
	client := &Client{
		getHTTPS: func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,

				Body: []byte(
					`{"data":null}`,
				),
			}, nil
		},
	}

	version, err := client.Version(
		context.Background(),
		testCredential(t),
	)

	if version != (VersionInfo{}) ||
		!errors.Is(err, ErrInvalidResponse) {
		t.Fatal("invalid typed version accepted")
	}

	resources, err := client.ClusterResources(
		context.Background(),
		testCredential(t),
	)

	if resources.Resources != nil ||
		!errors.Is(err, ErrInvalidResponse) {
		t.Fatal("invalid typed resource response accepted")
	}
}

func TestClientTypedResponseTransportFailure(t *testing.T) {
	client := &Client{
		getHTTPS: func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			return connectors.HTTPSResponse{},
				connectors.ErrTLSVerificationFailed
		},
	}

	result, err := client.ClusterResources(
		context.Background(),
		testCredential(t),
	)

	if result.Resources != nil || err == nil {
		t.Fatal("TLS verification failure accepted")
	}

	classification, classifyErr := ClassifyError(err)

	if classifyErr != nil ||
		classification !=
			connectors.CollectionTLSVerificationFailure {
		t.Fatal("typed client lost TLS failure classification")
	}
}
