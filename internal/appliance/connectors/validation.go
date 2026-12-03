package connectors

import (
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var (
	ErrInvalidConnectorConfig = errors.New(
		"invalid connector configuration",
	)

	ErrInvalidConnector = errors.New(
		"invalid connector record",
	)

	connectorIDPattern = regexp.MustCompile(
		`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`,
	)
)

func invalidConfig(reason string) error {
	return fmt.Errorf(
		"%w: %s",
		ErrInvalidConnectorConfig,
		reason,
	)
}

// ParseTargetAddress accepts canonical
// RFC 1918 private IPv4 address literals.
//
// Syntax validation does not authorize
// access to the supplied destination.
func ParseTargetAddress(
	value string,
) (netip.Addr, error) {
	address, err := netip.ParseAddr(value)

	if err != nil ||
		!address.Is4() ||
		!address.IsPrivate() ||
		address.String() != value {
		return netip.Addr{}, invalidConfig(
			"target must be a canonical private IPv4 address",
		)
	}

	return address, nil
}

// Validate verifies a complete nonsecret
// connector configuration.
//
// Disabled configurations must satisfy the
// same validation requirements as enabled
// configurations.
func (cfg ConnectorConfig) Validate() error {
	switch cfg.Type {
	case TypeProxmox:

	default:
		return invalidConfig(
			"unsupported connector type",
		)
	}

	if !validName(cfg.Name) {
		return invalidConfig(
			"invalid connector name",
		)
	}

	if !cfg.Address.Is4() ||
		!cfg.Address.IsPrivate() {
		return invalidConfig(
			"target must be a private IPv4 address",
		)
	}

	if cfg.Port == 0 {
		return invalidConfig(
			"target port must be nonzero",
		)
	}

	if cfg.ServerName != "" &&
		!validServerName(cfg.ServerName) {
		return invalidConfig(
			"invalid TLS server name",
		)
	}

	if cfg.Interval < MinInterval ||
		cfg.Interval > MaxInterval ||
		cfg.Interval%time.Second != 0 {
		return invalidConfig(
			"invalid collection interval",
		)
	}

	if cfg.Timeout < MinTimeout ||
		cfg.Timeout > MaxTimeout ||
		cfg.Timeout%time.Second != 0 ||
		cfg.Timeout >= cfg.Interval {
		return invalidConfig(
			"invalid collection timeout",
		)
	}

	return nil
}

// ValidConnectorID accepts canonical
// lowercase UUID version 4 identities.
func ValidConnectorID(id string) bool {
	return connectorIDPattern.MatchString(id)
}

// Validate verifies a persisted connector
// identity, configuration revision,
// timestamps, and configuration.
//
// A valid record does not establish that
// credentials or certificate trust material
// are available.
func (connector Connector) Validate() error {
	if !ValidConnectorID(connector.ID) {
		return fmt.Errorf(
			"%w: invalid identity",
			ErrInvalidConnector,
		)
	}

	if connector.Revision < 1 {
		return fmt.Errorf(
			"%w: invalid revision",
			ErrInvalidConnector,
		)
	}

	if !validTimestamp(connector.CreatedAt) ||
		!validTimestamp(connector.UpdatedAt) ||
		connector.UpdatedAt.Before(
			connector.CreatedAt,
		) {
		return fmt.Errorf(
			"%w: invalid timestamps",
			ErrInvalidConnector,
		)
	}

	if err := connector.Config.Validate(); err != nil {
		return fmt.Errorf(
			"%w: %w",
			ErrInvalidConnector,
			err,
		)
	}

	return nil
}

func validName(value string) bool {
	if len(value) == 0 ||
		len(value) > MaxNameBytes ||
		!utf8.ValidString(value) ||
		strings.TrimSpace(value) != value {
		return false
	}

	for _, character := range value {
		if unicode.IsControl(character) ||
			unicode.Is(unicode.Cf, character) ||
			unicode.Is(unicode.Zl, character) ||
			unicode.Is(unicode.Zp, character) {
			return false
		}
	}

	return true
}

// validServerName accepts canonical
// lowercase ASCII DNS identities.
//
// A TLS server name does not authorize
// DNS resolution or change the configured
// connection destination.
//
// An empty server name is handled by
// ConnectorConfig.Validate and indicates
// verification against the target IP.
func validServerName(value string) bool {
	if len(value) == 0 ||
		len(value) > MaxServerNameBytes {
		return false
	}

	if _, err := netip.ParseAddr(value); err == nil {
		return false
	}

	hasLetter := false

	for _, label := range strings.Split(
		value,
		".",
	) {
		if len(label) == 0 ||
			len(label) > 63 ||
			label[0] == '-' ||
			label[len(label)-1] == '-' {
			return false
		}

		for _, character := range label {
			switch {
			case character >= 'a' &&
				character <= 'z':

				hasLetter = true

			case character >= '0' &&
				character <= '9':

			case character == '-':

			default:
				return false
			}
		}
	}

	return hasLetter
}

// validTimestamp accepts positive Unix
// millisecond timestamps within the
// supported calendar range.
func validTimestamp(value time.Time) bool {
	utc := value.UTC()

	if utc.Year() < 1970 ||
		utc.Year() > 9999 {
		return false
	}

	millis := utc.UnixMilli()

	return millis > 0 &&
		millis <= 253402300799999 &&
		utc.Equal(
			utc.Truncate(time.Millisecond),
		)
}
