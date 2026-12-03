package connectors

import (
	"errors"
	"math"
	"net/netip"
	"testing"
	"time"
)

func testProvisionedConnectorState() ConnectorCredentialState {
	connector := validConnector()

	connector.Config.Enabled = true

	return ConnectorCredentialState{
		Connector:   connector,
		Generation:  1,
		Provisioned: true,
	}
}

func testConnectorMutationTime(
	state ConnectorCredentialState,
) time.Time {
	return state.Connector.UpdatedAt.Add(time.Second)
}

func TestConnectorCredentialStateValidation(t *testing.T) {
	connector := validConnector()
	connector.Config.Enabled = false

	valid := []ConnectorCredentialState{
		{
			Connector: connector,
		},
		{
			Connector:   connector,
			Generation:  1,
			Provisioned: true,
		},
		{
			Connector:  connector,
			Generation: 5,
		},
		testProvisionedConnectorState(),
	}

	for _, state := range valid {
		if err := state.Validate(); err != nil {
			t.Fatal(err)
		}
	}

	invalid := []ConnectorCredentialState{
		{},
		{
			Connector:  connector,
			Generation: -1,
		},
		{
			Connector:   connector,
			Provisioned: true,
		},
		{
			Connector: testProvisionedConnectorState().
				Connector,

			Generation: 1,
		},
	}

	for _, state := range invalid {
		if err := state.Validate(); !errors.Is(
			err,
			ErrInvalidConnectorCredentialState,
		) {
			t.Fatal("invalid credential state accepted")
		}
	}
}

func TestConnectorMutationOrdinaryUpdate(t *testing.T) {
	current := testProvisionedConnectorState()

	cfg := current.Connector.Config

	cfg.Name = "Renamed Proxmox"
	cfg.Interval = 120 * time.Second
	cfg.Timeout = 20 * time.Second

	now := testConnectorMutationTime(current)

	plan, err := PlanConnectorMutation(
		current,
		current.Connector.Revision,

		ConnectorMutation{
			Type:   MutationUpdate,
			Config: &cfg,
		},

		now,
	)

	if err != nil {
		t.Fatal(err)
	}

	if !plan.Changed ||
		plan.CredentialAction != CredentialActionPreserve {
		t.Fatal("ordinary update changed credential material")
	}

	if plan.Next.Generation != current.Generation ||
		!plan.Next.Provisioned ||
		!plan.Next.Connector.Config.Enabled {
		t.Fatal("ordinary update changed credential state")
	}

	if plan.Next.Connector.Config != cfg ||
		plan.Next.Connector.Revision !=
			current.Connector.Revision+1 ||
		!plan.Next.Connector.UpdatedAt.Equal(now) {
		t.Fatal("incorrect configuration transition")
	}
}

func TestConnectorMutationRequiresCredentialReplacement(
	t *testing.T,
) {
	current := testProvisionedConnectorState()

	tests := []struct {
		name   string
		mutate func(*ConnectorConfig)
	}{
		{
			"address",
			func(cfg *ConnectorConfig) {
				cfg.Address = netip.MustParseAddr(
					"192.168.1.21",
				)
			},
		},
		{
			"port",
			func(cfg *ConnectorConfig) {
				cfg.Port = 8443
			},
		},
		{
			"TLS server name",
			func(cfg *ConnectorConfig) {
				cfg.ServerName = "pve02.home.arpa"
			},
		},
		{
			"remove TLS server name",
			func(cfg *ConnectorConfig) {
				cfg.ServerName = ""
			},
		},
	}

	for _, enabled := range []bool{false, true} {
		current.Connector.Config.Enabled = enabled

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				cfg := current.Connector.Config
				tt.mutate(&cfg)

				plan, err := PlanConnectorMutation(
					current,
					current.Connector.Revision,

					ConnectorMutation{
						Type:   MutationUpdate,
						Config: &cfg,
					},

					testConnectorMutationTime(current),
				)

				if plan != (ConnectorMutationPlan{}) ||
					!errors.Is(
						err,
						ErrCredentialReplacementRequired,
					) {
					t.Fatal(
						"security configuration changed without replacement",
					)
				}
			})
		}
	}
}

func TestConnectorMutationUnprovisionedEndpointUpdate(
	t *testing.T,
) {
	connector := validConnector()
	connector.Config.Enabled = false

	current := ConnectorCredentialState{
		Connector: connector,
	}

	cfg := connector.Config

	cfg.Address = netip.MustParseAddr(
		"192.168.1.21",
	)

	plan, err := PlanConnectorMutation(
		current,
		connector.Revision,

		ConnectorMutation{
			Type:   MutationUpdate,
			Config: &cfg,
		},

		testConnectorMutationTime(current),
	)

	if err != nil {
		t.Fatal(err)
	}

	if !plan.Changed ||
		plan.Next.Provisioned ||
		plan.Next.Generation != 0 ||
		plan.Next.Connector.Config.Address != cfg.Address {
		t.Fatal("incorrect unprovisioned configuration update")
	}
}

func TestConnectorMutationCredentialReplacement(t *testing.T) {
	current := testProvisionedConnectorState()

	cfg := current.Connector.Config

	cfg.Enabled = false

	cfg.Address = netip.MustParseAddr(
		"192.168.1.21",
	)

	cfg.ServerName = "pve02.home.arpa"

	plan, err := PlanConnectorMutation(
		current,
		current.Connector.Revision,

		ConnectorMutation{
			Type:   MutationReplaceCredentials,
			Config: &cfg,
		},

		testConnectorMutationTime(current),
	)

	if err != nil {
		t.Fatal(err)
	}

	if !plan.Changed ||
		plan.CredentialAction != CredentialActionReplace {
		t.Fatal("credential replacement not requested")
	}

	if plan.Next.Generation != current.Generation+1 ||
		!plan.Next.Provisioned ||
		plan.Next.Connector.Config.Enabled {
		t.Fatal("incorrect replacement credential state")
	}

	if plan.Next.Connector.Revision !=
		current.Connector.Revision+1 {
		t.Fatal("replacement did not advance revision")
	}

	if plan.Next.Connector.Config != cfg {
		t.Fatal("replacement configuration was not preserved")
	}
}

func TestConnectorMutationCredentialReplacementRequiresDisabledConfig(
	t *testing.T,
) {
	current := testProvisionedConnectorState()

	cfg := current.Connector.Config

	_, err := PlanConnectorMutation(
		current,
		current.Connector.Revision,

		ConnectorMutation{
			Type:   MutationReplaceCredentials,
			Config: &cfg,
		},

		testConnectorMutationTime(current),
	)

	if !errors.Is(err, ErrInvalidConnectorMutation) {
		t.Fatal("replacement accepted enabled configuration")
	}
}

func TestConnectorMutationRemoveAndReprovision(t *testing.T) {
	current := testProvisionedConnectorState()

	removed, err := PlanConnectorMutation(
		current,
		current.Connector.Revision,

		ConnectorMutation{
			Type: MutationRemoveCredentials,
		},

		testConnectorMutationTime(current),
	)

	if err != nil {
		t.Fatal(err)
	}

	if !removed.Changed ||
		removed.CredentialAction != CredentialActionRemove ||
		removed.Next.Provisioned ||
		removed.Next.Connector.Config.Enabled {
		t.Fatal("credential removal did not disable connector")
	}

	if removed.Next.Generation != current.Generation {
		t.Fatal("credential removal reset generation")
	}

	cfg := removed.Next.Connector.Config

	replaced, err := PlanConnectorMutation(
		removed.Next,
		removed.Next.Connector.Revision,

		ConnectorMutation{
			Type:   MutationReplaceCredentials,
			Config: &cfg,
		},

		testConnectorMutationTime(removed.Next),
	)

	if err != nil {
		t.Fatal(err)
	}

	if replaced.Next.Generation != current.Generation+1 ||
		!replaced.Next.Provisioned ||
		replaced.Next.Connector.Config.Enabled {
		t.Fatal("incorrect reprovisioned credential state")
	}
}

func TestConnectorMutationEnableDisable(t *testing.T) {
	current := testProvisionedConnectorState()

	disabled, err := PlanConnectorMutation(
		current,
		current.Connector.Revision,

		ConnectorMutation{
			Type: MutationDisable,
		},

		testConnectorMutationTime(current),
	)

	if err != nil {
		t.Fatal(err)
	}

	if disabled.Next.Connector.Config.Enabled ||
		!disabled.Next.Provisioned ||
		disabled.Next.Generation != current.Generation ||
		disabled.CredentialAction != CredentialActionPreserve {
		t.Fatal("disabling changed credential material")
	}

	enabled, err := PlanConnectorMutation(
		disabled.Next,
		disabled.Next.Connector.Revision,

		ConnectorMutation{
			Type: MutationEnable,
		},

		testConnectorMutationTime(disabled.Next),
	)

	if err != nil {
		t.Fatal(err)
	}

	if !enabled.Next.Connector.Config.Enabled ||
		enabled.Next.Generation != current.Generation ||
		enabled.CredentialAction != CredentialActionPreserve {
		t.Fatal("incorrect enable transition")
	}
}

func TestConnectorMutationEnableRequiresCredentials(t *testing.T) {
	connector := validConnector()
	connector.Config.Enabled = false

	current := ConnectorCredentialState{
		Connector:  connector,
		Generation: 2,
	}

	_, err := PlanConnectorMutation(
		current,
		connector.Revision,

		ConnectorMutation{
			Type: MutationEnable,
		},

		testConnectorMutationTime(current),
	)

	if !errors.Is(err, ErrConnectorCredentialRequired) {
		t.Fatal("unprovisioned connector was enabled")
	}
}

func TestConnectorMutationNoOp(t *testing.T) {
	current := testProvisionedConnectorState()

	cfg := current.Connector.Config

	mutations := []ConnectorMutation{
		{
			Type:   MutationUpdate,
			Config: &cfg,
		},
		{
			Type: MutationEnable,
		},
	}

	for _, mutation := range mutations {
		plan, err := PlanConnectorMutation(
			current,
			current.Connector.Revision,
			mutation,
			testConnectorMutationTime(current),
		)

		if err != nil {
			t.Fatal(err)
		}

		if plan.Changed ||
			plan.Next != current ||
			plan.CredentialAction != CredentialActionPreserve {
			t.Fatal("no-op mutation changed connector state")
		}
	}
}

func TestConnectorMutationRejectsStaleRevision(t *testing.T) {
	current := testProvisionedConnectorState()
	current.Connector.Revision = 2

	plan, err := PlanConnectorMutation(
		current,
		1,

		ConnectorMutation{
			Type: MutationDisable,
		},

		testConnectorMutationTime(current),
	)

	if plan != (ConnectorMutationPlan{}) ||
		!errors.Is(err, ErrConnectorRevisionConflict) {
		t.Fatal("stale connector revision accepted")
	}
}

func TestConnectorMutationRevisionExhaustion(t *testing.T) {
	current := testProvisionedConnectorState()

	current.Connector.Revision = math.MaxInt64

	_, err := PlanConnectorMutation(
		current,
		current.Connector.Revision,

		ConnectorMutation{
			Type: MutationDisable,
		},

		testConnectorMutationTime(current),
	)

	if !errors.Is(err, ErrConnectorRevisionExhausted) {
		t.Fatal("connector revision overflow was not prevented")
	}
}

func TestConnectorMutationGenerationExhaustion(t *testing.T) {
	current := testProvisionedConnectorState()
	current.Generation = math.MaxInt64

	cfg := current.Connector.Config
	cfg.Enabled = false

	_, err := PlanConnectorMutation(
		current,
		current.Connector.Revision,

		ConnectorMutation{
			Type:   MutationReplaceCredentials,
			Config: &cfg,
		},

		testConnectorMutationTime(current),
	)

	if !errors.Is(err, ErrCredentialGenerationExhausted) {
		t.Fatal("credential generation overflow was not prevented")
	}
}

func TestConnectorMutationRejectsInvalidRequests(t *testing.T) {
	current := testProvisionedConnectorState()

	enabledChanged := current.Connector.Config
	enabledChanged.Enabled = false

	invalidConfig := current.Connector.Config
	invalidConfig.Port = 0

	tests := []ConnectorMutation{
		{},
		{
			Type: MutationUpdate,
		},
		{
			Type: MutationReplaceCredentials,
		},
		{
			Type:   MutationUpdate,
			Config: &enabledChanged,
		},
		{
			Type:   MutationUpdate,
			Config: &invalidConfig,
		},
		{
			Type:   MutationEnable,
			Config: &enabledChanged,
		},
		{
			Type:   MutationDisable,
			Config: &enabledChanged,
		},
		{
			Type:   MutationRemoveCredentials,
			Config: &enabledChanged,
		},
	}

	for _, mutation := range tests {
		plan, err := PlanConnectorMutation(
			current,
			current.Connector.Revision,
			mutation,
			testConnectorMutationTime(current),
		)

		if err == nil ||
			plan != (ConnectorMutationPlan{}) {
			t.Fatal("invalid mutation accepted")
		}
	}
}

func TestConnectorMutationRejectsInvalidTime(t *testing.T) {
	current := testProvisionedConnectorState()

	for _, now := range []time.Time{
		{},
		current.Connector.UpdatedAt.Add(-time.Second),
		current.Connector.UpdatedAt.Add(time.Nanosecond),
	} {
		plan, err := PlanConnectorMutation(
			current,
			current.Connector.Revision,

			ConnectorMutation{
				Type: MutationDisable,
			},

			now,
		)

		if plan != (ConnectorMutationPlan{}) ||
			!errors.Is(err, ErrInvalidConnectorMutation) {
			t.Fatal("invalid mutation timestamp accepted")
		}
	}
}
