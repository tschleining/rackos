package proxmox

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tschleining/rackos/internal/appliance/connectors"
	"github.com/tschleining/rackos/internal/appliance/outbound"
)

func testCollectionState() connectors.ConnectorCredentialState {
	now := time.Now().UTC().Truncate(
		time.Millisecond,
	)

	return connectors.ConnectorCredentialState{
		Connector: connectors.Connector{
			ID: "00000000-0000-4000-8000-000000000001",

			Revision: 1,

			Config: testProxmoxClientConfig(),

			CreatedAt: now.Add(-time.Minute),
			UpdatedAt: now.Add(-time.Minute),
		},

		Generation:  1,
		Provisioned: true,
	}
}

func testCollectionProtector(
	t *testing.T,
) *connectors.CredentialProtector {
	t.Helper()

	// Synthetic encryption key used only
	// for controlled regression testing.
	key := bytes.Repeat(
		[]byte{0x42},
		connectors.CredentialKeyBytes,
	)

	defer clear(key)

	cipher, err := connectors.NewCredentialCipher(
		key,
	)

	if err != nil {
		t.Fatal(err)
	}

	fingerprint := sha256.Sum256(key)

	protector, err :=
		connectors.NewCredentialProtector(
			connectors.LoadedCredentialKey{
				Cipher:      cipher,
				Fingerprint: fingerprint,
			},

			fingerprint,
		)

	if err != nil {
		t.Fatal(err)
	}

	return protector
}

func testCollectionRecord(
	t *testing.T,
	protector *connectors.CredentialProtector,
	state connectors.ConnectorCredentialState,
) connectors.ProtectedCredentialRecord {
	t.Helper()

	encoded, err := EncodeCredential(
		testCredential(t),
	)

	if err != nil {
		t.Fatal(err)
	}

	defer clear(encoded)

	record, err := protector.Protect(
		state.Connector,
		state.Generation,

		connectors.CertificateTrustConfig{
			Mode: connectors.TrustModeSystem,
		},

		encoded,
	)

	if err != nil {
		t.Fatal(err)
	}

	return record
}

func testCollectionPolicy(
	t *testing.T,
) outbound.DestinationPolicy {
	t.Helper()

	policy, err := outbound.NewDestinationPolicy(
		[]string{"192.168.1.0/24"},
	)

	if err != nil {
		t.Fatal(err)
	}

	return policy
}

func testCollectionInterfaces() (
	[]netip.Prefix,
	error,
) {
	return []netip.Prefix{
		netip.MustParsePrefix("127.0.0.1/8"),
		netip.MustParsePrefix("192.168.1.5/24"),
	}, nil
}

func testCollector(
	t *testing.T,
	protector *connectors.CredentialProtector,
) *Collector {
	t.Helper()

	policy := testCollectionPolicy(t)

	collector := NewCollector(
		policy,
		protector,
	)

	// Preserve real shared destination authorization
	// with controlled appliance interface information.
	collector.authorize = func(
		address netip.Addr,
	) error {
		return policy.AuthorizeWithInterfaces(
			address,
			testCollectionInterfaces,
		)
	}

	// Unexpected API client construction must
	// fail the test rather than access a network.
	collector.newClient = func(
		connectors.ConnectorConfig,
		connectors.CertificateTrust,
	) (*Client, error) {
		t.Fatal("unexpected API client construction")
		return nil, ErrClientUnavailable
	}

	return collector
}

func setCollectionTransport(
	collector *Collector,
	get func(
		context.Context,
		string,
		string,
	) (connectors.HTTPSResponse, error),
) {
	collector.newClient = func(
		connectors.ConnectorConfig,
		connectors.CertificateTrust,
	) (*Client, error) {
		return &Client{
			getHTTPS: get,
		}, nil
	}
}

func assertCollectionResult(
	t *testing.T,
	state connectors.ConnectorCredentialState,
	result connectors.CollectionResult,
	want connectors.CollectionClassification,
) {
	t.Helper()

	if result.Classification != want {
		t.Fatalf(
			"expected classification %s, got %s",
			want,
			result.Classification,
		)
	}

	if result.ConnectorID != state.Connector.ID ||
		result.Revision != state.Connector.Revision {
		t.Fatal("collection result ownership changed")
	}

	if err := result.ValidateForConnector(
		state.Connector,
	); err != nil {
		t.Fatal(err)
	}

	if result.Duration < 0 ||
		result.Duration%time.Millisecond != 0 {
		t.Fatal("invalid collection duration")
	}

	if want == connectors.CollectionSuccess {
		if result.Resources == nil {
			t.Fatal("successful collection has no snapshot")
		}
	} else if result.Resources != nil {
		t.Fatal("failed collection returned resources")
	}
}

func assertNoCollectionResult(
	t *testing.T,
	result connectors.CollectionResult,
) {
	t.Helper()

	if !reflect.DeepEqual(
		result,
		connectors.CollectionResult{},
	) {
		t.Fatal("operation returned an unexpected collection result")
	}
}

func TestCollectorSuccessfulCollection(t *testing.T) {
	state := testCollectionState()

	protector := testCollectionProtector(t)

	record := testCollectionRecord(
		t,
		protector,
		state,
	)

	collector := testCollector(
		t,
		protector,
	)

	calls := 0

	setCollectionTransport(
		collector,

		func(
			ctx context.Context,
			path string,
			authorization string,
		) (connectors.HTTPSResponse, error) {
			calls++

			if path != clusterResourcesPath {
				t.Fatal("unexpected collection endpoint")
			}

			if authorization !=
				"PVEAPIToken="+testTokenID+"="+testTokenSecret {
				t.Fatal("incorrect collection authorization")
			}

			deadline, ok := ctx.Deadline()

			if !ok {
				t.Fatal("collection deadline missing")
			}

			if remaining := time.Until(deadline); remaining <= 0 ||
				remaining > state.Connector.Config.Timeout {
				t.Fatal("incorrect collection deadline")
			}

			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,

				Body: []byte(
					testClusterResourcesJSON,
				),
			}, nil
		},
	)

	result, err := collector.Collect(
		context.Background(),
		state,
		&record,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertCollectionResult(
		t,
		state,
		result,
		connectors.CollectionSuccess,
	)

	if calls != 1 {
		t.Fatal("collection performed unexpected API requests")
	}

	if len(result.Resources) != 4 {
		t.Fatal("incorrect collected resource count")
	}

	if result.Resources[0].Kind != connectors.ResourceNode ||
		result.Resources[1].Kind != connectors.ResourceVirtualMachine ||
		result.Resources[2].Kind != connectors.ResourceContainer ||
		result.Resources[3].Kind != connectors.ResourceStorage {
		t.Fatal("incorrect collected resource kinds")
	}
}

func TestCollectorEmptyObservation(t *testing.T) {
	state := testCollectionState()

	protector := testCollectionProtector(t)

	record := testCollectionRecord(t, protector, state)

	collector := testCollector(t, protector)

	setCollectionTransport(
		collector,

		func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(`{"data":[]}`),
			}, nil
		},
	)

	result, err := collector.Collect(
		context.Background(),
		state,
		&record,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertCollectionResult(
		t,
		state,
		result,
		connectors.CollectionSuccess,
	)

	if len(result.Resources) != 0 {
		t.Fatal("empty observation fabricated resources")
	}
}

func TestCollectorRejectsDisabledConnector(t *testing.T) {
	state := testCollectionState()

	state.Connector.Config.Enabled = false

	collector := testCollector(t, nil)

	result, err := collector.Collect(
		context.Background(),
		state,
		nil,
	)

	if !errors.Is(err, ErrConnectorDisabled) {
		t.Fatal("disabled connector was executed")
	}

	assertNoCollectionResult(t, result)
}

func TestCollectorRejectsInvalidState(t *testing.T) {
	state := testCollectionState()

	state.Provisioned = false

	collector := testCollector(t, nil)

	result, err := collector.Collect(
		context.Background(),
		state,
		nil,
	)

	if !errors.Is(err, ErrInvalidCollectionState) {
		t.Fatal("invalid enabled credential state accepted")
	}

	assertNoCollectionResult(t, result)
}

func TestCollectorZeroValue(t *testing.T) {
	var zero Collector

	for _, collector := range []*Collector{
		nil,
		&zero,
	} {
		result, err := collector.Collect(
			context.Background(),
			testCollectionState(),
			nil,
		)

		if !errors.Is(err, ErrCollectorUnavailable) {
			t.Fatal("uninitialized collector accepted execution")
		}

		assertNoCollectionResult(t, result)
	}
}

func TestCollectorRejectsFutureConfigurationTimestamp(t *testing.T) {
	state := testCollectionState()

	state.Connector.UpdatedAt =
		time.Now().UTC().Add(time.Hour).Truncate(
			time.Millisecond,
		)

	collector := testCollector(t, nil)

	result, err := collector.Collect(
		context.Background(),
		state,
		nil,
	)

	if !errors.Is(err, ErrInvalidCollectionClock) {
		t.Fatal("future configuration timestamp accepted")
	}

	assertNoCollectionResult(t, result)
}

func TestCollectorProductionPolicyDenied(t *testing.T) {
	state := testCollectionState()

	protector := testCollectionProtector(t)

	record := testCollectionRecord(t, protector, state)

	collector := NewCollector(
		outbound.DestinationPolicy{},
		protector,
	)

	result, err := collector.Collect(
		context.Background(),
		state,
		&record,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertCollectionResult(
		t,
		state,
		result,
		connectors.CollectionPolicyDenied,
	)
}

func TestCollectorPolicyDenialPrecedesCredentialAccess(t *testing.T) {
	state := testCollectionState()

	collector := NewCollector(
		outbound.DestinationPolicy{},
		nil,
	)

	result, err := collector.Collect(
		context.Background(),
		state,
		nil,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertCollectionResult(
		t,
		state,
		result,
		connectors.CollectionPolicyDenied,
	)
}

func TestCollectorUnavailableCredentialProtector(t *testing.T) {
	state := testCollectionState()

	collector := testCollector(t, nil)

	result, err := collector.Collect(
		context.Background(),
		state,
		nil,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertCollectionResult(
		t,
		state,
		result,
		connectors.CollectionCredentialUnavailable,
	)
}

func TestCollectorMissingCredentialRecord(t *testing.T) {
	state := testCollectionState()

	protector := testCollectionProtector(t)

	collector := testCollector(t, protector)

	result, err := collector.Collect(
		context.Background(),
		state,
		nil,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertCollectionResult(
		t,
		state,
		result,
		connectors.CollectionCredentialUnavailable,
	)
}

func TestCollectorRejectsInvalidCredentialRecords(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(
			*connectors.ConnectorCredentialState,
			*connectors.ProtectedCredentialRecord,
		)
		want connectors.CollectionClassification
	}{
		{
			"tampered envelope",

			func(
				_ *connectors.ConnectorCredentialState,
				record *connectors.ProtectedCredentialRecord,
			) {
				record.Envelope[len(record.Envelope)-1] ^= 0x01
			},

			connectors.CollectionCredentialUnavailable,
		},
		{
			"obsolete credential generation",

			func(
				state *connectors.ConnectorCredentialState,
				_ *connectors.ProtectedCredentialRecord,
			) {
				state.Generation++
			},

			connectors.CollectionCredentialUnavailable,
		},
		{
			"changed destination",

			func(
				state *connectors.ConnectorCredentialState,
				_ *connectors.ProtectedCredentialRecord,
			) {
				state.Connector.Config.Address =
					netip.MustParseAddr("192.168.1.21")
			},

			connectors.CollectionCredentialUnavailable,
		},
		{
			"invalid certificate trust",

			func(
				_ *connectors.ConnectorCredentialState,
				record *connectors.ProtectedCredentialRecord,
			) {
				record.Trust.Mode = connectors.TrustModeCustom

				record.Trust.CABundle =
					[]byte("invalid certificate")
			},

			connectors.CollectionTrustUnavailable,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := testCollectionState()

			protector := testCollectionProtector(t)

			record := testCollectionRecord(
				t,
				protector,
				state,
			)

			tt.mutate(&state, &record)

			collector := testCollector(t, protector)

			result, err := collector.Collect(
				context.Background(),
				state,
				&record,
			)

			if err != nil {
				t.Fatal(err)
			}

			assertCollectionResult(
				t,
				state,
				result,
				tt.want,
			)
		})
	}
}

func TestCollectorRejectsInvalidDecryptedCredential(t *testing.T) {
	state := testCollectionState()

	protector := testCollectionProtector(t)

	record, err := protector.Protect(
		state.Connector,
		state.Generation,

		connectors.CertificateTrustConfig{
			Mode: connectors.TrustModeSystem,
		},

		[]byte("invalid Proxmox credential encoding"),
	)

	if err != nil {
		t.Fatal(err)
	}

	collector := testCollector(t, protector)

	result, err := collector.Collect(
		context.Background(),
		state,
		&record,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertCollectionResult(
		t,
		state,
		result,
		connectors.CollectionCredentialUnavailable,
	)
}

func TestCollectorPlatformFailures(t *testing.T) {
	tests := []struct {
		name   string
		status int
		body   string
		rawErr error

		want connectors.CollectionClassification
	}{
		{
			"connection refused",
			0,
			"",
			outbound.ErrDialRefused,
			connectors.CollectionNetworkFailure,
		},
		{
			"TLS verification",
			0,
			"",
			connectors.ErrTLSVerificationFailed,
			connectors.CollectionTLSVerificationFailure,
		},
		{
			"destination denied during dial",
			0,
			"",
			outbound.ErrDestinationDenied,
			connectors.CollectionPolicyDenied,
		},
		{
			"request timeout",
			0,
			"",
			context.DeadlineExceeded,
			connectors.CollectionTimeout,
		},
		{
			"authentication failed",
			401,
			"synthetic diagnostic",
			nil,
			connectors.CollectionAuthenticationFailed,
		},
		{
			"authorization denied",
			403,
			"",
			nil,
			connectors.CollectionAuthorizationDenied,
		},
		{
			"upstream failure",
			503,
			"",
			nil,
			connectors.CollectionHTTPStatusFailure,
		},
		{
			"invalid JSON",
			200,
			`{"data":null}`,
			nil,
			connectors.CollectionInvalidResponse,
		},
		{
			"malformed supported resource",
			200,
			`{"data":[{"id":"qemu/100","type":"qemu"}]}`,
			nil,
			connectors.CollectionInvalidResponse,
		},
		{
			"response too large",
			0,
			"",
			connectors.ErrHTTPSResponseTooLarge,
			connectors.CollectionResourceLimit,
		},
		{
			"unexpected local failure",
			0,
			"",
			errors.New("synthetic-sensitive-diagnostic"),
			connectors.CollectionInternalFailure,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			state := testCollectionState()

			protector := testCollectionProtector(t)

			record := testCollectionRecord(
				t,
				protector,
				state,
			)

			collector := testCollector(t, protector)

			calls := 0

			setCollectionTransport(
				collector,

				func(
					context.Context,
					string,
					string,
				) (connectors.HTTPSResponse, error) {
					calls++

					return connectors.HTTPSResponse{
						StatusCode: tt.status,
						Body:       []byte(tt.body),
					}, tt.rawErr
				},
			)

			result, err := collector.Collect(
				context.Background(),
				state,
				&record,
			)

			if err != nil {
				t.Fatal(err)
			}

			assertCollectionResult(
				t,
				state,
				result,
				tt.want,
			)

			if calls != 1 {
				t.Fatal("failed collection was retried")
			}
		})
	}
}

func TestCollectorNormalizationFailure(t *testing.T) {
	state := testCollectionState()

	protector := testCollectionProtector(t)

	record := testCollectionRecord(t, protector, state)

	collector := testCollector(t, protector)

	// A long node identifier fits the external
	// identifier limit but cannot become a valid
	// normalized display name.
	nodeID := strings.Repeat(
		"a",
		connectors.MaxResourceNameBytes+1,
	)

	body := `{"data":[` +
		`{"id":"node/valid","type":"node"},` +
		`{"id":"node/` + nodeID + `","type":"node"}` +
		`]}`

	setCollectionTransport(
		collector,

		func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(body),
			}, nil
		},
	)

	result, err := collector.Collect(
		context.Background(),
		state,
		&record,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertCollectionResult(
		t,
		state,
		result,
		connectors.CollectionInvalidResponse,
	)
}

func TestCollectorConfiguredTimeout(t *testing.T) {
	state := testCollectionState()

	state.Connector.Config.Timeout =
		connectors.MinTimeout

	protector := testCollectionProtector(t)

	record := testCollectionRecord(t, protector, state)

	collector := testCollector(t, protector)

	setCollectionTransport(
		collector,

		func(
			ctx context.Context,
			_ string,
			_ string,
		) (connectors.HTTPSResponse, error) {
			<-ctx.Done()

			return connectors.HTTPSResponse{},
				ctx.Err()
		},
	)

	result, err := collector.Collect(
		context.Background(),
		state,
		&record,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertCollectionResult(
		t,
		state,
		result,
		connectors.CollectionTimeout,
	)

	if result.Duration < connectors.MinTimeout-time.Millisecond {
		t.Fatal("collection timeout completed prematurely")
	}
}

func TestCollectorCanceledBeforeExecution(t *testing.T) {
	collector := testCollector(t, nil)

	collector.authorize = func(
		netip.Addr,
	) error {
		t.Fatal("canceled collection attempted authorization")
		return nil
	}

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	cancel()

	result, err := collector.Collect(
		ctx,
		testCollectionState(),
		nil,
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("collection cancellation was not respected")
	}

	assertNoCollectionResult(t, result)
}

func TestCollectorCancellationDuringAuthorization(t *testing.T) {
	state := testCollectionState()

	protector := testCollectionProtector(t)

	record := testCollectionRecord(t, protector, state)

	collector := testCollector(t, protector)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	defer cancel()

	collector.authorize = func(
		netip.Addr,
	) error {
		cancel()

		return nil
	}

	result, err := collector.Collect(
		ctx,
		state,
		&record,
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("canceled authorization produced observation")
	}

	assertNoCollectionResult(t, result)
}

func TestCollectorParentCancellationDiscardsResponse(t *testing.T) {
	state := testCollectionState()

	protector := testCollectionProtector(t)

	record := testCollectionRecord(t, protector, state)

	collector := testCollector(t, protector)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)

	defer cancel()

	setCollectionTransport(
		collector,

		func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			cancel()

			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(testClusterResourcesJSON),
			}, nil
		},
	)

	result, err := collector.Collect(
		ctx,
		state,
		&record,
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("canceled parent collection returned observation")
	}

	assertNoCollectionResult(t, result)
}

func TestCollectorParentDeadlineDoesNotPublish(t *testing.T) {
	state := testCollectionState()

	protector := testCollectionProtector(t)

	record := testCollectionRecord(t, protector, state)

	collector := testCollector(t, protector)

	ctx, cancel := context.WithTimeout(
		context.Background(),
		100*time.Millisecond,
	)

	defer cancel()

	setCollectionTransport(
		collector,

		func(
			requestCtx context.Context,
			_ string,
			_ string,
		) (connectors.HTTPSResponse, error) {
			<-requestCtx.Done()

			return connectors.HTTPSResponse{},
				requestCtx.Err()
		},
	)

	result, err := collector.Collect(
		ctx,
		state,
		&record,
	)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("parent deadline incorrectly classified")
	}

	assertNoCollectionResult(t, result)
}

func TestCollectorDiscardsLateSuccessfulResponse(t *testing.T) {
	state := testCollectionState()

	state.Connector.Config.Timeout =
		connectors.MinTimeout

	protector := testCollectionProtector(t)

	record := testCollectionRecord(t, protector, state)

	collector := testCollector(t, protector)

	setCollectionTransport(
		collector,

		func(
			ctx context.Context,
			_ string,
			_ string,
		) (connectors.HTTPSResponse, error) {
			<-ctx.Done()

			// Simulate a transport returning
			// success after its deadline.
			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(testClusterResourcesJSON),
			}, nil
		},
	)

	result, err := collector.Collect(
		context.Background(),
		state,
		&record,
	)

	if err != nil {
		t.Fatal(err)
	}

	assertCollectionResult(
		t,
		state,
		result,
		connectors.CollectionTimeout,
	)
}

func TestCollectorPreservesCredentialRecord(t *testing.T) {
	state := testCollectionState()

	protector := testCollectionProtector(t)

	record := testCollectionRecord(t, protector, state)

	original := bytes.Clone(record.Envelope)

	collector := testCollector(t, protector)

	setCollectionTransport(
		collector,

		func(
			context.Context,
			string,
			string,
		) (connectors.HTTPSResponse, error) {
			return connectors.HTTPSResponse{
				StatusCode: http.StatusOK,
				Body:       []byte(`{"data":[]}`),
			}, nil
		},
	)

	for index := 0; index < 2; index++ {
		result, err := collector.Collect(
			context.Background(),
			state,
			&record,
		)

		if err != nil {
			t.Fatal(err)
		}

		assertCollectionResult(
			t,
			state,
			result,
			connectors.CollectionSuccess,
		)
	}

	if !bytes.Equal(record.Envelope, original) {
		t.Fatal("collection modified stored credential envelope")
	}
}
