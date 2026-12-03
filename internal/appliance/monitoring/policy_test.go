package monitoring

import (
	"errors"
	"fmt"
	"net/netip"
	"reflect"
	"testing"
)

func testInterfaceLoader(
	values ...string,
) func() ([]netip.Prefix, error) {
	return func() ([]netip.Prefix, error) {
		prefixes := make(
			[]netip.Prefix,
			0,
			len(values),
		)

		for _, value := range values {
			prefixes = append(
				prefixes,
				netip.MustParsePrefix(value),
			)
		}

		return prefixes, nil
	}
}

func TestDestinationPolicyValidNetworks(t *testing.T) {
	tests := [][]string{
		nil,
		{},
		{"10.0.0.0/8"},
		{"172.16.0.0/12"},
		{"192.168.0.0/16"},
		{"192.168.1.0/24"},
		{"192.168.1.10/32"},
		{"192.168.1.10/31"},
		{
			"10.0.0.0/24",
			"172.16.0.0/24",
			"192.168.1.0/24",
		},
	}

	for i, values := range tests {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			_, err := NewDestinationPolicy(values)

			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestDestinationPolicyRejectsInvalidNetworks(t *testing.T) {
	tests := [][]string{
		{""},
		{"192.168.1.10"},
		{"192.168.1.1/24"},
		{"192.168.1.0/024"},
		{"192.168.01.0/24"},
		{" 192.168.1.0/24"},
		{"192.168.1.0/24 "},
		{"192.168.1.0/33"},
		{"192.168.1.0/-1"},
		{"192.168.1.0/24,10.0.0.0/8"},
		{"0.0.0.0/0"},
		{"10.0.0.0/7"},
		{"172.0.0.0/8"},
		{"172.16.0.0/11"},
		{"192.168.0.0/15"},
		{"127.0.0.0/8"},
		{"169.254.0.0/16"},
		{"100.64.0.0/10"},
		{"8.8.8.0/24"},
		{"224.0.0.0/4"},
		{"::/0"},
		{"fd00::/8"},
		{"::ffff:192.168.1.0/120"},
		{
			"192.168.1.0/24",
			"192.168.1.0/24",
		},
		{
			"192.168.0.0/16",
			"192.168.1.0/24",
		},
		{
			"192.168.1.0/24",
			"192.168.0.0/16",
		},
		{
			"10.0.0.0/24",
			"8.8.8.0/24",
		},
	}

	for i, values := range tests {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			policy, err := NewDestinationPolicy(values)

			if !errors.Is(
				err,
				ErrInvalidNetworkPolicy,
			) {
				t.Fatal("invalid network policy accepted")
			}

			if !reflect.DeepEqual(
				policy,
				DestinationPolicy{},
			) {
				t.Fatal("partially valid policy returned")
			}
		})
	}
}

func TestDestinationPolicyNetworkLimit(t *testing.T) {
	values := make(
		[]string,
		0,
		MaxAllowedNetworks+1,
	)

	for i := 0; i < MaxAllowedNetworks; i++ {
		values = append(
			values,
			fmt.Sprintf("10.0.%d.0/24", i),
		)
	}

	if _, err := NewDestinationPolicy(values); err != nil {
		t.Fatal(err)
	}

	values = append(values, "10.1.0.0/24")

	_, err := NewDestinationPolicy(values)

	if !errors.Is(err, ErrInvalidNetworkPolicy) {
		t.Fatal("network limit not enforced")
	}
}

func TestDestinationPolicyAuthorization(t *testing.T) {
	policy, err := NewDestinationPolicy([]string{
		"192.168.1.0/24",
		"10.10.0.0/16",
	})

	if err != nil {
		t.Fatal(err)
	}

	interfaces := testInterfaceLoader(
		"127.0.0.1/8",
		"192.168.1.5/24",
		"10.10.1.1/24",
		"::1/128",
		"fd00::1/64",
	)

	tests := []struct {
		address string
		allowed bool
	}{
		{"192.168.1.1", true},
		{"192.168.1.10", true},
		{"192.168.1.254", true},
		{"10.10.0.10", true},
		{"10.10.1.20", true},

		// Outside permitted networks.
		{"192.168.2.10", false},
		{"10.11.0.1", false},
		{"172.16.0.1", false},

		// Appliance interface addresses.
		{"192.168.1.5", false},
		{"10.10.1.1", false},

		// Allowlist network boundaries.
		{"192.168.1.0", false},
		{"192.168.1.255", false},
		{"10.10.0.0", false},
		{"10.10.255.255", false},

		// More specific local interface boundaries.
		{"10.10.1.0", false},
		{"10.10.1.255", false},

		// Prohibited address classes.
		{"127.0.0.1", false},
		{"0.0.0.0", false},
		{"169.254.169.254", false},
		{"100.64.0.1", false},
		{"8.8.8.8", false},
		{"224.0.0.1", false},
		{"255.255.255.255", false},
		{"::1", false},
		{"fd00::1", false},
		{"::ffff:192.168.1.10", false},
	}

	for _, tc := range tests {
		t.Run(tc.address, func(t *testing.T) {
			address := netip.MustParseAddr(tc.address)

			err := policy.authorize(
				address,
				interfaces,
			)

			if tc.allowed {
				if err != nil {
					t.Fatal(err)
				}

				return
			}

			if !errors.Is(err, ErrDestinationDenied) {
				t.Fatal("prohibited destination accepted")
			}
		})
	}
}

func TestDestinationPolicyDenyByDefault(t *testing.T) {
	empty, err := NewDestinationPolicy(nil)

	if err != nil {
		t.Fatal(err)
	}

	for _, policy := range []DestinationPolicy{
		{},
		empty,
	} {
		err := policy.authorize(
			netip.MustParseAddr("192.168.1.10"),
			func() ([]netip.Prefix, error) {
				t.Fatal("unexpected interface enumeration")
				return nil, nil
			},
		)

		if !errors.Is(err, ErrDestinationDenied) {
			t.Fatal("empty policy permitted a destination")
		}
	}
}

func TestDestinationPolicySkipsLookupForDeniedTarget(t *testing.T) {
	policy, err := NewDestinationPolicy([]string{
		"192.168.1.0/24",
	})

	if err != nil {
		t.Fatal(err)
	}

	for _, address := range []netip.Addr{
		{},
		netip.MustParseAddr("192.168.2.1"),
		netip.MustParseAddr("192.168.1.0"),
		netip.MustParseAddr("192.168.1.255"),
		netip.MustParseAddr("127.0.0.1"),
		netip.MustParseAddr("8.8.8.8"),
	} {
		err := policy.authorize(
			address,
			func() ([]netip.Prefix, error) {
				t.Fatal("unexpected interface enumeration")
				return nil, nil
			},
		)

		if !errors.Is(err, ErrDestinationDenied) {
			t.Fatal("prohibited destination accepted")
		}
	}
}

func TestDestinationPolicyInterfaceFailure(t *testing.T) {
	policy, err := NewDestinationPolicy([]string{
		"192.168.1.0/24",
	})

	if err != nil {
		t.Fatal(err)
	}

	target := netip.MustParseAddr("192.168.1.10")

	loaders := []func() ([]netip.Prefix, error){
		nil,

		func() ([]netip.Prefix, error) {
			return nil, errors.New("synthetic interface failure")
		},

		func() ([]netip.Prefix, error) {
			return nil, nil
		},

		func() ([]netip.Prefix, error) {
			return []netip.Prefix{{}}, nil
		},

		testInterfaceLoader("::1/128"),

		testInterfaceLoader(
			"127.0.0.1/8",
			"::ffff:192.168.1.10/128",
		),
	}

	for i, loader := range loaders {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			err := policy.authorize(target, loader)

			if !errors.Is(
				err,
				ErrInterfaceStateUnavailable,
			) {
				t.Fatal("interface failure did not fail closed")
			}
		})
	}
}

func TestDestinationPolicyRefreshesInterfaceState(t *testing.T) {
	policy, err := NewDestinationPolicy([]string{
		"192.168.1.0/24",
	})

	if err != nil {
		t.Fatal(err)
	}

	target := netip.MustParseAddr("192.168.1.10")
	calls := 0

	loader := func() ([]netip.Prefix, error) {
		calls++

		if calls == 1 {
			return []netip.Prefix{
				netip.MustParsePrefix("192.168.1.5/24"),
			}, nil
		}

		return []netip.Prefix{
			netip.MustParsePrefix("192.168.1.10/24"),
		}, nil
	}

	if err := policy.authorize(target, loader); err != nil {
		t.Fatal(err)
	}

	if err := policy.authorize(target, loader); !errors.Is(
		err,
		ErrDestinationDenied,
	) {
		t.Fatal("new appliance interface address was permitted")
	}

	if calls != 2 {
		t.Fatal("interface state was not refreshed")
	}
}

func TestDestinationPolicyPointToPointAndHostRoutes(t *testing.T) {
	policy, err := NewDestinationPolicy([]string{
		"10.20.0.0/31",
		"10.20.0.5/32",
	})

	if err != nil {
		t.Fatal(err)
	}

	interfaces := testInterfaceLoader(
		"127.0.0.1/8",
		"10.20.0.0/31",
	)

	if err := policy.authorize(
		netip.MustParseAddr("10.20.0.0"),
		interfaces,
	); !errors.Is(err, ErrDestinationDenied) {
		t.Fatal("local point-to-point address accepted")
	}

	for _, value := range []string{
		"10.20.0.1",
		"10.20.0.5",
	} {
		if err := policy.authorize(
			netip.MustParseAddr(value),
			interfaces,
		); err != nil {
			t.Fatal(err)
		}
	}

	if err := policy.authorize(
		netip.MustParseAddr("10.20.0.5"),
		testInterfaceLoader(
			"127.0.0.1/8",
			"10.20.0.5/32",
		),
	); !errors.Is(err, ErrDestinationDenied) {
		t.Fatal("local host-route address accepted")
	}
}

func TestDestinationPolicyCopiesConfiguration(t *testing.T) {
	values := []string{"192.168.1.0/24"}

	policy, err := NewDestinationPolicy(values)

	if err != nil {
		t.Fatal(err)
	}

	values[0] = "10.0.0.0/8"

	interfaces := testInterfaceLoader(
		"192.168.1.5/24",
	)

	if err := policy.authorize(
		netip.MustParseAddr("192.168.1.10"),
		interfaces,
	); err != nil {
		t.Fatal(err)
	}

	if err := policy.authorize(
		netip.MustParseAddr("10.0.0.1"),
		interfaces,
	); !errors.Is(err, ErrDestinationDenied) {
		t.Fatal("external configuration modified policy")
	}
}

func TestDestinationPolicyPreservesErrorContract(
	t *testing.T,
) {
	_, err := NewDestinationPolicy(
		[]string{"invalid"},
	)

	if err != ErrInvalidNetworkPolicy {
		t.Fatal(
			"monitoring network policy error changed",
		)
	}

	if err.Error() !=
		"invalid monitoring network policy" {
		t.Fatal(
			"monitoring network policy diagnostic changed",
		)
	}

	policy, err := NewDestinationPolicy(
		[]string{"192.168.1.0/24"},
	)

	if err != nil {
		t.Fatal(err)
	}

	err = policy.Authorize(
		netip.MustParseAddr("10.0.0.1"),
	)

	if err != ErrDestinationDenied {
		t.Fatal(
			"monitoring destination error changed",
		)
	}

	if err.Error() !=
		"monitoring destination denied" {
		t.Fatal(
			"monitoring destination diagnostic changed",
		)
	}

	err = policy.authorize(
		netip.MustParseAddr("192.168.1.10"),
		func() ([]netip.Prefix, error) {
			return nil, errors.New(
				"synthetic sensitive diagnostic",
			)
		},
	)

	if err != ErrInterfaceStateUnavailable {
		t.Fatal(
			"monitoring interface error changed",
		)
	}

	if err.Error() !=
		"monitoring interface state unavailable" {
		t.Fatal(
			"monitoring interface diagnostic changed",
		)
	}
}
