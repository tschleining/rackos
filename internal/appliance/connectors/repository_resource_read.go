package connectors

import (
	"context"
	"database/sql"
	"errors"
)

var ErrInvalidStoredResource = errors.New(
	"invalid stored connector resource",
)

func observationOptionalInt(
	value sql.NullInt64,
) *int64 {
	if !value.Valid {
		return nil
	}

	result := value.Int64

	return &result
}

func observationOptionalFloat(
	value sql.NullFloat64,
) *float64 {
	if !value.Valid {
		return nil
	}

	result := value.Float64

	return &result
}

func scanStoredResource(
	row connectorStateScanner,
	expectedSequence int64,
) (Resource, error) {
	var resource Resource

	var sequence int64
	var kind string
	var state string

	var shared sql.NullInt64
	var cpu sql.NullFloat64
	var cpuCount sql.NullInt64
	var memoryUsed sql.NullInt64
	var memoryTotal sql.NullInt64
	var diskUsed sql.NullInt64
	var diskTotal sql.NullInt64
	var uptime sql.NullInt64

	err := row.Scan(
		&sequence,
		&kind,
		&resource.ExternalID,
		&resource.Name,
		&state,
		&resource.NodeID,
		&shared,
		&cpu,
		&cpuCount,
		&memoryUsed,
		&memoryTotal,
		&diskUsed,
		&diskTotal,
		&uptime,
	)
	if err != nil {
		return Resource{}, err
	}

	if sequence != expectedSequence {
		return Resource{}, ErrInvalidStoredResource
	}

	resource.Kind = ResourceKind(kind)
	resource.State = ResourceState(state)

	if shared.Valid {
		if shared.Int64 != 0 && shared.Int64 != 1 {
			return Resource{}, ErrInvalidStoredResource
		}

		value := shared.Int64 == 1

		resource.SharedStorage = &value
	}

	resource.Measurements = ResourceMeasurements{
		CPUUtilization: observationOptionalFloat(cpu),
		CPUCount:       observationOptionalInt(cpuCount),

		MemoryUsedBytes:  observationOptionalInt(memoryUsed),
		MemoryTotalBytes: observationOptionalInt(memoryTotal),

		DiskUsedBytes:  observationOptionalInt(diskUsed),
		DiskTotalBytes: observationOptionalInt(diskTotal),

		UptimeSeconds: observationOptionalInt(uptime),
	}

	if err := resource.Validate(); err != nil {
		return Resource{}, ErrInvalidStoredResource
	}

	return resource, nil
}
func readSnapshotResourcesTx(
	ctx context.Context,
	tx *sql.Tx,
	connectorID string,
	sequence int64,
	expectedCount int,
) ([]Resource, error) {
	if sequence < 1 ||
		expectedCount < 0 ||
		expectedCount > MaxResourcesPerCollection {
		return nil, ErrInvalidStoredCollection
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT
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
		FROM connector_resources
		WHERE connector_id = ?
		ORDER BY kind, external_id
		LIMIT ?
	`,
		connectorID,
		MaxResourcesPerCollection+1,
	)

	if err != nil {
		return nil, connectorRepositoryError(ctx)
	}
	defer rows.Close()

	resources := make(
		[]Resource,
		0,
		expectedCount,
	)

	seen := make(
		map[ResourceKey]struct{},
		expectedCount,
	)

	for rows.Next() {
		if len(resources) >= expectedCount {
			return nil, ErrInvalidStoredCollection
		}

		resource, err := scanStoredResource(
			rows,
			sequence,
		)

		if errors.Is(err, ErrInvalidStoredResource) {
			return nil, err
		}

		if err != nil {
			return nil, connectorRepositoryError(ctx)
		}

		key := resource.Key()

		if _, exists := seen[key]; exists {
			return nil, ErrInvalidStoredResource
		}

		seen[key] = struct{}{}

		resources = append(resources, resource)
	}

	if err := rows.Err(); err != nil {
		return nil, connectorRepositoryError(ctx)
	}

	if err := rows.Close(); err != nil {
		return nil, connectorRepositoryError(ctx)
	}

	if len(resources) != expectedCount {
		return nil, ErrInvalidStoredCollection
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return resources, nil
}
