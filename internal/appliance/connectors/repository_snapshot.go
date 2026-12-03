package connectors

import (
	"context"
	"database/sql"
)

func replaceResourceSnapshotTx(
	ctx context.Context,
	tx *sql.Tx,
	result CollectionResult,
	sequence int64,
) error {
	if result.Classification != CollectionSuccess ||
		result.Resources == nil ||
		sequence < 1 {
		return ErrInvalidCollectionResult
	}

	// Cascading deletion removes all resources
	// belonging to the previously retained snapshot.
	if err := invalidateConnectorSnapshotTx(
		ctx,
		tx,
		result.ConnectorID,
	); err != nil {
		return err
	}

	_, err := tx.ExecContext(ctx, `
		INSERT INTO connector_resource_snapshots (
			connector_id,
			collection_sequence
		)
		VALUES (?, ?)
	`,
		result.ConnectorID,
		sequence,
	)

	if err != nil {
		return connectorRepositoryError(ctx)
	}

	if err := insertSnapshotResourcesTx(
		ctx,
		tx,
		result.ConnectorID,
		sequence,
		result.Resources,
	); err != nil {
		return err
	}

	var count int

	err = tx.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM connector_resources
		WHERE connector_id = ?
			AND collection_sequence = ?
	`,
		result.ConnectorID,
		sequence,
	).Scan(&count)

	if err != nil {
		return connectorRepositoryError(ctx)
	}

	if count != len(result.Resources) {
		return ErrInvalidCollectionResult
	}

	return nil
}

// insertSnapshotResourcesTx persists normalized
// resources without changing measurement precision
// or converting unavailable measurements to zero.
func insertSnapshotResourcesTx(
	ctx context.Context,
	tx *sql.Tx,
	connectorID string,
	sequence int64,
	resources []Resource,
) error {
	if resources == nil ||
		len(resources) > MaxResourcesPerCollection {
		return ErrInvalidCollectionResult
	}

	statement, err := tx.PrepareContext(ctx, `
		INSERT INTO connector_resources (
			connector_id,
			collection_sequence,
			kind,
			external_id,
			name,
			state,
			node_id,
			shared_storage,
			cpu_utilization,
			cpu_count,
			memory_used_bytes,
			memory_total_bytes,
			disk_used_bytes,
			disk_total_bytes,
			uptime_seconds
		)
		VALUES (
			?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?
		)
	`)

	if err != nil {
		return connectorRepositoryError(ctx)
	}
	defer statement.Close()

	for _, resource := range resources {
		if err := ctx.Err(); err != nil {
			return err
		}

		if err := resource.Validate(); err != nil {
			return ErrInvalidCollectionResult
		}

		m := resource.Measurements

		var shared any

		if resource.SharedStorage != nil {
			shared = 0

			if *resource.SharedStorage {
				shared = 1
			}
		}

		inserted, err := statement.ExecContext(
			ctx,
			connectorID,
			sequence,
			string(resource.Kind),
			resource.ExternalID,
			resource.Name,
			string(resource.State),
			resource.NodeID,
			shared,
			m.CPUUtilization,
			m.CPUCount,
			m.MemoryUsedBytes,
			m.MemoryTotalBytes,
			m.DiskUsedBytes,
			m.DiskTotalBytes,
			m.UptimeSeconds,
		)

		if err != nil {
			return connectorRepositoryError(ctx)
		}

		affected, err := inserted.RowsAffected()

		if err != nil || affected != 1 {
			return connectorRepositoryError(ctx)
		}
	}

	if err := statement.Close(); err != nil {
		return connectorRepositoryError(ctx)
	}

	return ctx.Err()
}
