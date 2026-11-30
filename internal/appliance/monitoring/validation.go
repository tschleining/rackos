package monitoring

import (
	"errors"
	"fmt"
	"net/netip"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

var ErrInvalidCheckConfig = errors.New(
	"invalid monitoring check configuration",
)

func invalidConfig(reason string) error {
	return fmt.Errorf(
		"%w: %s",
		ErrInvalidCheckConfig,
		reason,
	)
}

// ParseTargetAddress accepts canonical private IPv4
// address literals.
//
// Destination authorization is separate from syntax
// validation and must also be enforced before execution.
func ParseTargetAddress(value string) (netip.Addr, error) {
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

// Validate verifies a complete check configuration,
// including configurations that are currently disabled.
//
// Successful validation does not authorize a network
// connection.
func (cfg CheckConfig) Validate() error {
	if !validName(cfg.Name) {
		return invalidConfig("invalid check name")
	}

	if !cfg.Address.Is4() || !cfg.Address.IsPrivate() {
		return invalidConfig(
			"target must be a private IPv4 address",
		)
	}

	if cfg.Port == 0 {
		return invalidConfig("target port must be nonzero")
	}

	if cfg.Interval < MinInterval ||
		cfg.Interval > MaxInterval ||
		cfg.Interval%time.Second != 0 {
		return invalidConfig("invalid execution interval")
	}

	if cfg.Timeout < MinTimeout ||
		cfg.Timeout > MaxTimeout ||
		cfg.Timeout%time.Second != 0 ||
		cfg.Timeout >= cfg.Interval {
		return invalidConfig("invalid execution timeout")
	}

	switch cfg.Type {
	case TypeTCP:
		if cfg.Path != "" || cfg.ServerName != "" {
			return invalidConfig(
				"TCP checks do not accept HTTP or TLS settings",
			)
		}

	case TypeHTTP:
		if !validHTTPPath(cfg.Path) {
			return invalidConfig("invalid HTTP request path")
		}

		if cfg.ServerName != "" {
			return invalidConfig(
				"HTTP checks do not accept a TLS server name",
			)
		}

	case TypeHTTPS:
		if !validHTTPPath(cfg.Path) {
			return invalidConfig("invalid HTTPS request path")
		}

		if cfg.ServerName != "" &&
			!validServerName(cfg.ServerName) {
			return invalidConfig("invalid TLS server name")
		}

	default:
		return invalidConfig("unsupported check type")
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

// validHTTPPath intentionally supports a restricted
// subset of origin-relative HTTP paths.
//
// Escaped characters and ambiguous path normalization
// are not supported by the initial executor.
func validHTTPPath(value string) bool {
	if len(value) == 0 ||
		len(value) > MaxPathBytes ||
		value[0] != '/' ||
		strings.Contains(value, "//") {
		return false
	}

	for _, character := range value {
		switch {
		case character >= 'a' && character <= 'z':
		case character >= 'A' && character <= 'Z':
		case character >= '0' && character <= '9':
		case character == '/':
		case character == '-':
		case character == '_':
		case character == '.':
		case character == '~':
		default:
			return false
		}
	}

	for _, segment := range strings.Split(value, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}

	return true
}

// validServerName accepts canonical lowercase ASCII
// DNS names for TLS verification.
//
// A server name does not authorize DNS resolution
// or change the outbound connection destination.
func validServerName(value string) bool {
	if len(value) == 0 ||
		len(value) > MaxServerNameBytes {
		return false
	}

	if _, err := netip.ParseAddr(value); err == nil {
		return false
	}

	hasLetter := false

	for _, label := range strings.Split(value, ".") {
		if len(label) == 0 ||
			len(label) > 63 ||
			label[0] == '-' ||
			label[len(label)-1] == '-' {
			return false
		}

		for _, character := range label {
			switch {
			case character >= 'a' && character <= 'z':
				hasLetter = true

			case character >= '0' && character <= '9':

			case character == '-':

			default:
				return false
			}
		}
	}

	return hasLetter
}
