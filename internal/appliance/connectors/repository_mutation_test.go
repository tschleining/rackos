package connectors

import (
	"bytes"
	"context"
	"errors"
	"net/netip"
	"reflect"
	"testing"
	"time"
)

func TestConnectorRepositoryMutationUpdate(t *testing.T) {
	ctx := context.Background()

	r, _ := openTestConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	now := current.Connector.UpdatedAt.Add(time.Second)

	r.now = func() time.Time {
		return now
	}

	cfg := current.Connector.Config

	cfg.Name = "Updated Proxmox"
	cfg.Interval = 120 * time.Second
	cfg.Timeout = 20 * time.Second

	next, err := r.MutateConfig(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
		ConnectorMutation{
			Type:   MutationUpdate,
			Config: &cfg,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if next.Connector.Config != cfg ||
		next.Connector.Revision != 2 ||
		next.Generation != current.Generation ||
		next.Provisioned != current.Provisioned {
		t.Fatal("incorrect configuration transition")
	}

	if !next.Connector.UpdatedAt.Equal(now) {
		t.Fatal("incorrect configuration update timestamp")
	}

	stored, err := r.Get(ctx, current.Connector.ID)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(next, stored) {
		t.Fatal("configuration mutation was not persisted")
	}
}

func TestConnectorRepositoryMutationNoOp(t *testing.T) {
	ctx := context.Background()

	r, _ := openTestConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	cfg := current.Connector.Config

	r.now = func() time.Time {
		return current.Connector.UpdatedAt.Add(time.Hour)
	}

	next, err := r.MutateConfig(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
		ConnectorMutation{
			Type:   MutationUpdate,
			Config: &cfg,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(current, next) {
		t.Fatal("no-op mutation changed connector state")
	}
}

func TestConnectorRepositoryMutationRevisionConflict(
	t *testing.T,
) {
	ctx := context.Background()

	r, _ := openTestConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	cfg := current.Connector.Config
	cfg.Name = "Conflicting update"

	_, err := r.MutateConfig(
		ctx,
		current.Connector.ID,
		current.Connector.Revision+1,
		ConnectorMutation{
			Type:   MutationUpdate,
			Config: &cfg,
		},
	)

	if !errors.Is(err, ErrConnectorRevisionConflict) {
		t.Fatal("incorrect expected revision was accepted")
	}

	stored, err := r.Get(ctx, current.Connector.ID)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(current, stored) {
		t.Fatal("conflicting mutation changed stored state")
	}
}

func TestConnectorRepositoryMutationEnableRequiresCredentials(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	_, err := r.MutateConfig(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
		ConnectorMutation{
			Type: MutationEnable,
		},
	)

	if !errors.Is(err, ErrConnectorCredentialRequired) {
		t.Fatal("unprovisioned connector was enabled")
	}
}
func TestConnectorRepositoryMutationEnableDisable(
	t *testing.T,
) {
	ctx := context.Background()

	r, _ := openTestConnectorRepository(t)

	current := seedRepositoryProvisionedConnector(t, r)

	_, original, err := r.CollectionInput(
		ctx,
		current.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	enabled, err := r.MutateConfig(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
		ConnectorMutation{
			Type: MutationEnable,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if !enabled.Connector.Config.Enabled ||
		enabled.Connector.Revision != 3 ||
		enabled.Generation != 1 ||
		!enabled.Provisioned {
		t.Fatal("incorrect enable transition")
	}

	disabled, err := r.MutateConfig(
		ctx,
		enabled.Connector.ID,
		enabled.Connector.Revision,
		ConnectorMutation{
			Type: MutationDisable,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if disabled.Connector.Config.Enabled ||
		disabled.Connector.Revision != 4 ||
		disabled.Generation != 1 ||
		!disabled.Provisioned {
		t.Fatal("incorrect disable transition")
	}

	stored, record, err := r.CollectionInput(
		ctx,
		disabled.Connector.ID,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(disabled, stored) {
		t.Fatal("incorrect persisted disable transition")
	}

	if !bytes.Equal(record.Envelope, original.Envelope) {
		t.Fatal("enable or disable modified credential material")
	}
}

func TestConnectorRepositoryMutationUnprovisionedEndpoint(
	t *testing.T,
) {
	r, _ := openTestConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	cfg := current.Connector.Config

	cfg.Address = netip.MustParseAddr("192.168.1.42")

	next, err := r.MutateConfig(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
		ConnectorMutation{
			Type:   MutationUpdate,
			Config: &cfg,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if next.Connector.Config.Address != cfg.Address ||
		next.Provisioned ||
		next.Generation != 0 {
		t.Fatal("incorrect unprovisioned endpoint transition")
	}
}

func TestConnectorRepositoryMutationProvisionedEndpoint(
	t *testing.T,
) {
	ctx := context.Background()

	r, _ := openTestConnectorRepository(t)

	current := seedRepositoryProvisionedConnector(t, r)

	cfg := current.Connector.Config

	cfg.Address = netip.MustParseAddr("192.168.1.42")

	_, err := r.MutateConfig(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
		ConnectorMutation{
			Type:   MutationUpdate,
			Config: &cfg,
		},
	)

	if !errors.Is(err, ErrCredentialReplacementRequired) {
		t.Fatal("provisioned endpoint changed without credentials")
	}

	stored, err := r.Get(ctx, current.Connector.ID)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(current, stored) {
		t.Fatal("rejected endpoint mutation changed state")
	}
}
func TestConnectorRepositoryMutationRejectsCredentialActions(
	t *testing.T,
) {
	ctx := context.Background()

	r, _ := openTestConnectorRepository(t)

	current := seedRepositoryProvisionedConnector(t, r)

	cfg := current.Connector.Config

	for _, mutation := range []ConnectorMutation{
		{
			Type:   MutationReplaceCredentials,
			Config: &cfg,
		},
		{
			Type: MutationRemoveCredentials,
		},
	} {
		_, err := r.MutateConfig(
			ctx,
			current.Connector.ID,
			current.Connector.Revision,
			mutation,
		)

		if !errors.Is(err, ErrInvalidConnectorMutation) {
			t.Fatal("ordinary mutation accepted credential action")
		}
	}

	stored, err := r.Get(ctx, current.Connector.ID)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(current, stored) {
		t.Fatal("rejected credential mutation changed state")
	}
}

func TestConnectorRepositoryMutationTransactionRollback(
	t *testing.T,
) {
	ctx := context.Background()

	r, db := openTestConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	cfg := current.Connector.Config
	cfg.Name = "Uncommitted update"

	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()

	_, err = r.mutateConfigTx(
		ctx,
		tx,
		current.Connector.ID,
		current.Connector.Revision,
		ConnectorMutation{
			Type:   MutationUpdate,
			Config: &cfg,
		},
	)
	if err != nil {
		t.Fatal(err)
	}

	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	stored, err := r.Get(ctx, current.Connector.ID)
	if err != nil {
		t.Fatal(err)
	}

	if !reflect.DeepEqual(current, stored) {
		t.Fatal("rolled-back mutation changed configuration")
	}
}

func TestConnectorRepositoryMutationCanceled(t *testing.T) {
	r, _ := openTestConnectorRepository(t)

	current := createTestRepositoryConnector(t, r)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	_, err := r.MutateConfig(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
		ConnectorMutation{
			Type: MutationDisable,
		},
	)

	if !errors.Is(err, context.Canceled) {
		t.Fatal("canceled configuration mutation accepted")
	}
}
