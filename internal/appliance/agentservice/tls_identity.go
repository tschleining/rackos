package agentservice

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"

	"google.golang.org/grpc/codes"
	grpccredentials "google.golang.org/grpc/credentials"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
)

func agentTLSState(
	ctx context.Context,
) (tls.ConnectionState, error) {
	remote, ok := peer.FromContext(ctx)

	if !ok || remote == nil {
		return tls.ConnectionState{},
			status.Error(
				codes.Unauthenticated,
				"TLS authentication required",
			)
	}

	info, ok :=
		remote.AuthInfo.(grpccredentials.TLSInfo)

	if !ok ||
		!info.State.HandshakeComplete ||
		info.State.Version < tls.VersionTLS13 {
		return tls.ConnectionState{},
			status.Error(
				codes.Unauthenticated,
				"TLS authentication required",
			)
	}

	return info.State, nil
}

// verifiedAgentCertificate retrieves the leaf
// certificate authenticated by the TLS transport.
//
// Certificate data supplied through request fields
// or arbitrary gRPC metadata is never trusted.
func verifiedAgentCertificate(
	ctx context.Context,
) (*x509.Certificate, error) {
	state, err := agentTLSState(ctx)

	if err != nil {
		return nil, err
	}

	if len(state.PeerCertificates) == 0 ||
		state.PeerCertificates[0] == nil {
		return nil, status.Error(
			codes.Unauthenticated,
			"client certificate required",
		)
	}

	leaf := state.PeerCertificates[0]

	for _, chain := range state.VerifiedChains {
		if len(chain) != 0 &&
			chain[0] != nil &&
			bytes.Equal(chain[0].Raw, leaf.Raw) {
			return leaf, nil
		}
	}

	return nil, status.Error(
		codes.Unauthenticated,
		"verified client certificate required",
	)
}
