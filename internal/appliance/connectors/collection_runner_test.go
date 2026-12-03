package connectors

import (
	"context"
	"errors"
	"testing"
)

// runnerTestCollector adapts a controlled function
// to the native collection interface.
type runnerTestCollector func(
	context.Context,
	ConnectorCredentialState,
	*ProtectedCredentialRecord,
) (CollectionResult, error)

func (collector runnerTestCollector) Collect(
	ctx context.Context,
	state ConnectorCredentialState,
	record *ProtectedCredentialRecord,
) (CollectionResult, error) {
	return collector(ctx, state, record)
}

func TestCollectionRunnerSuccess(t *testing.T) {
	repository, _ := openTestConnectorRepository(t)

	current := publicationTestState(t, repository)

	calls := 0

	collector := runnerTestCollector(func(
		ctx context.Context,
		state ConnectorCredentialState,
		record *ProtectedCredentialRecord,
	) (CollectionResult, error) {
		calls++

		if state != current {
			t.Fatal("incorrect authoritative collection state")
		}

		if record == nil ||
			record.ConnectorID != state.Connector.ID ||
			record.Generation != state.Generation {
			t.Fatal("incorrect protected credential input")
		}

		return publicationTestResult(
			state,
			1,
			CollectionSuccess,
		), nil
	})

	runner := NewCollectionRunner(
		repository,
		collector,
	)

	sequence, err := runner.Run(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	if sequence < 1 || calls != 1 {
		t.Fatal("incorrect collection execution")
	}

	requirePublishedSnapshot(
		t,
		repository,
		current.Connector.ID,
		sequence,
		1,
	)

	requirePublicationHistoryCount(
		t,
		repository,
		current.Connector.ID,
		1,
	)
}

func TestCollectionRunnerClassifiedFailure(t *testing.T) {
	repository, _ := openTestConnectorRepository(t)

	current := publicationTestState(t, repository)

	first := requirePublishedCollection(
		t,
		repository,
		publicationTestResult(
			current,
			1,
			CollectionSuccess,
		),
	)

	collector := runnerTestCollector(func(
		_ context.Context,
		state ConnectorCredentialState,
		_ *ProtectedCredentialRecord,
	) (CollectionResult, error) {
		return publicationTestResult(
			state,
			2,
			CollectionTimeout,
		), nil
	})

	runner := NewCollectionRunner(
		repository,
		collector,
	)

	sequence, err := runner.Run(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
	)
	if err != nil {
		t.Fatal(err)
	}

	if sequence <= first {
		t.Fatal("classified failure was not published")
	}

	observation := requireConnectorObservation(
		t,
		repository,
		current.Connector.ID,
	)

	if observation.Availability != "unavailable" ||
		observation.Freshness != SnapshotFreshnessStale ||
		observation.Latest == nil ||
		observation.Latest.Sequence != sequence {
		t.Fatal("incorrect classified failure observation")
	}

	requirePublishedSnapshot(
		t,
		repository,
		current.Connector.ID,
		first,
		1,
	)
}
func TestCollectionRunnerObsoleteBeforeExecution(
	t *testing.T,
) {
	ctx := context.Background()

	for _, scenario := range []string{
		"revision changed",
		"disabled",
		"deleted",
	} {
		t.Run(scenario, func(t *testing.T) {
			repository, _ := openTestConnectorRepository(t)

			current := publicationTestState(t, repository)

			id := current.Connector.ID
			revision := current.Connector.Revision

			switch scenario {
			case "revision changed":
				cfg := current.Connector.Config
				cfg.Name = "Updated configuration"

				_, err := repository.MutateConfig(
					ctx,
					id,
					revision,
					ConnectorMutation{
						Type:   MutationUpdate,
						Config: &cfg,
					},
				)
				if err != nil {
					t.Fatal(err)
				}

			case "disabled":
				disabled, err := repository.MutateConfig(
					ctx,
					id,
					revision,
					ConnectorMutation{
						Type: MutationDisable,
					},
				)
				if err != nil {
					t.Fatal(err)
				}

				// Even a matching disabled revision
				// must not execute.
				revision = disabled.Connector.Revision

			case "deleted":
				if err := repository.Delete(
					ctx,
					id,
					revision,
				); err != nil {
					t.Fatal(err)
				}
			}

			calls := 0

			collector := runnerTestCollector(func(
				_ context.Context,
				_ ConnectorCredentialState,
				_ *ProtectedCredentialRecord,
			) (CollectionResult, error) {
				calls++

				return CollectionResult{}, nil
			})

			runner := NewCollectionRunner(
				repository,
				collector,
			)

			sequence, err := runner.Run(
				ctx,
				id,
				revision,
			)

			if sequence != 0 ||
				!errors.Is(
					err,
					ErrCollectionPublicationObsolete,
				) {
				t.Fatal("obsolete scheduled execution was accepted")
			}

			if calls != 0 {
				t.Fatal("obsolete connector initiated collection")
			}

			requirePublicationHistoryCount(
				t,
				repository,
				id,
				0,
			)
		})
	}
}
func TestCollectionRunnerObsoleteDuringExecution(
	t *testing.T,
) {
	repository, _ := openTestConnectorRepository(t)

	current := publicationTestState(t, repository)

	collector := runnerTestCollector(func(
		ctx context.Context,
		state ConnectorCredentialState,
		_ *ProtectedCredentialRecord,
	) (CollectionResult, error) {
		// Simulate an administrator updating the
		// connector while collection is in progress.
		cfg := state.Connector.Config
		cfg.Name = "Concurrent configuration update"

		_, err := repository.MutateConfig(
			ctx,
			state.Connector.ID,
			state.Connector.Revision,
			ConnectorMutation{
				Type:   MutationUpdate,
				Config: &cfg,
			},
		)
		if err != nil {
			t.Fatal(err)
		}

		return publicationTestResult(
			state,
			1,
			CollectionSuccess,
		), nil
	})

	runner := NewCollectionRunner(
		repository,
		collector,
	)

	sequence, err := runner.Run(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
	)

	if sequence != 0 ||
		!errors.Is(err, ErrCollectionPublicationObsolete) {
		t.Fatal("obsolete in-flight result was published")
	}

	requirePublicationHistoryCount(
		t,
		repository,
		current.Connector.ID,
		0,
	)
}
func TestCollectionRunnerCanceledBeforeExecution(
	t *testing.T,
) {
	repository, _ := openTestConnectorRepository(t)

	current := publicationTestState(t, repository)

	calls := 0

	collector := runnerTestCollector(func(
		_ context.Context,
		_ ConnectorCredentialState,
		_ *ProtectedCredentialRecord,
	) (CollectionResult, error) {
		calls++

		return CollectionResult{}, nil
	})

	runner := NewCollectionRunner(
		repository,
		collector,
	)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	cancel()

	sequence, err := runner.Run(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
	)

	if sequence != 0 ||
		!errors.Is(err, context.Canceled) ||
		calls != 0 {
		t.Fatal("canceled collection initiated execution")
	}
}

func TestCollectionRunnerCanceledDuringExecution(
	t *testing.T,
) {
	repository, _ := openTestConnectorRepository(t)

	current := publicationTestState(t, repository)

	ctx, cancel := context.WithCancel(
		context.Background(),
	)
	defer cancel()

	collector := runnerTestCollector(func(
		_ context.Context,
		state ConnectorCredentialState,
		_ *ProtectedCredentialRecord,
	) (CollectionResult, error) {
		cancel()

		// Simulate a collector returning a successful
		// result despite its parent being canceled.
		return publicationTestResult(
			state,
			1,
			CollectionSuccess,
		), nil
	})

	runner := NewCollectionRunner(
		repository,
		collector,
	)

	sequence, err := runner.Run(
		ctx,
		current.Connector.ID,
		current.Connector.Revision,
	)

	if sequence != 0 ||
		!errors.Is(err, context.Canceled) {
		t.Fatal("canceled collection published a result")
	}

	requirePublicationHistoryCount(
		t,
		repository,
		current.Connector.ID,
		0,
	)
}
func TestCollectionRunnerInvalidResult(t *testing.T) {
	repository, _ := openTestConnectorRepository(t)

	current := publicationTestState(t, repository)

	collector := runnerTestCollector(func(
		_ context.Context,
		state ConnectorCredentialState,
		_ *ProtectedCredentialRecord,
	) (CollectionResult, error) {
		result := publicationTestResult(
			state,
			1,
			CollectionSuccess,
		)

		result.Revision++

		return result, nil
	})

	runner := NewCollectionRunner(
		repository,
		collector,
	)

	sequence, err := runner.Run(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
	)

	if sequence != 0 ||
		!errors.Is(err, ErrInvalidCollectionResult) {
		t.Fatal("collector returned an unauthorized revision")
	}

	requirePublicationHistoryCount(
		t,
		repository,
		current.Connector.ID,
		0,
	)
}

func TestCollectionRunnerExecutionFailure(t *testing.T) {
	repository, _ := openTestConnectorRepository(t)

	current := publicationTestState(t, repository)

	synthetic := errors.New(
		"synthetic sensitive collector error",
	)

	collector := runnerTestCollector(func(
		_ context.Context,
		_ ConnectorCredentialState,
		_ *ProtectedCredentialRecord,
	) (CollectionResult, error) {
		return CollectionResult{}, synthetic
	})

	runner := NewCollectionRunner(
		repository,
		collector,
	)

	sequence, err := runner.Run(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
	)

	if sequence != 0 ||
		err != ErrCollectionExecutionFailure ||
		errors.Is(err, synthetic) {
		t.Fatal("collector execution error was not sanitized")
	}

	requirePublicationHistoryCount(
		t,
		repository,
		current.Connector.ID,
		0,
	)
}
func TestCollectionRunnerUnavailable(t *testing.T) {
	repository, _ := openTestConnectorRepository(t)

	current := publicationTestState(t, repository)

	collector := runnerTestCollector(func(
		_ context.Context,
		_ ConnectorCredentialState,
		_ *ProtectedCredentialRecord,
	) (CollectionResult, error) {
		t.Fatal("unavailable runner initiated collection")

		return CollectionResult{}, nil
	})

	for _, runner := range []*CollectionRunner{
		nil,
		{},
		NewCollectionRunner(nil, collector),
		NewCollectionRunner(repository, nil),
	} {
		sequence, err := runner.Run(
			context.Background(),
			current.Connector.ID,
			current.Connector.Revision,
		)

		if sequence != 0 ||
			!errors.Is(err, ErrCollectionRunnerUnavailable) {
			t.Fatal("unavailable runner accepted collection")
		}
	}
}

func TestCollectionRunnerInvalidJob(t *testing.T) {
	repository, _ := openTestConnectorRepository(t)

	current := publicationTestState(t, repository)

	collector := runnerTestCollector(func(
		_ context.Context,
		_ ConnectorCredentialState,
		_ *ProtectedCredentialRecord,
	) (CollectionResult, error) {
		t.Fatal("invalid job initiated collection")

		return CollectionResult{}, nil
	})

	runner := NewCollectionRunner(
		repository,
		collector,
	)

	tests := []struct {
		id       string
		revision int64
	}{
		{"invalid", 1},
		{"", 1},
		{current.Connector.ID, 0},
		{current.Connector.ID, -1},
	}

	for _, tt := range tests {
		sequence, err := runner.Run(
			context.Background(),
			tt.id,
			tt.revision,
		)

		if sequence != 0 ||
			!errors.Is(err, ErrInvalidScheduledCollection) {
			t.Fatal("invalid scheduled collection was accepted")
		}
	}
}

func TestCollectionRunnerRepositoryFailure(t *testing.T) {
	repository, db := openTestConnectorRepository(t)

	current := publicationTestState(t, repository)

	collector := runnerTestCollector(func(
		_ context.Context,
		_ ConnectorCredentialState,
		_ *ProtectedCredentialRecord,
	) (CollectionResult, error) {
		t.Fatal("failed repository initiated collection")

		return CollectionResult{}, nil
	})

	runner := NewCollectionRunner(
		repository,
		collector,
	)

	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	sequence, err := runner.Run(
		context.Background(),
		current.Connector.ID,
		current.Connector.Revision,
	)

	if sequence != 0 ||
		!errors.Is(err, ErrConnectorRepositoryFailure) {
		t.Fatal("repository failure incorrectly classified")
	}
}
