import type {
  ConnectorID,
  ConnectorRevision,
  ConnectorConfig,
  ConnectorUpdateRequest,
  ConnectorCredentialRequest,
  ConnectorConfiguration,
  ConnectorListResponse,
  ConnectorCollection,
  ConnectorHistoryResponse,
  ConnectorResource,
  ConnectorSnapshot,
  ConnectorObservation,
} from "./connectors";

import {
  isDeviceID,
  timestampMillis,
} from "./validation";

import {
  isMonitoringAddress,
} from "./monitoring-validation";

export const MAX_CONNECTORS = 32;
export const MAX_CONNECTOR_HISTORY = 128;
export const MAX_CONNECTOR_RESOURCES = 4096;
export const MAX_CONNECTOR_CA_BYTES = 256 * 1024;

const MAX_INT64 = 9223372036854775807n;
const MAX_DURATION_MILLIS = 9_223_372_036_854;

const configFields = [
  "name",
  "type",
  "address",
  "port",
  "server_name",
  "interval_seconds",
  "timeout_seconds",
] as const;

const configurationFields = [
  ...configFields,
  "id",
  "revision",
  "enabled",
  "credentials_provisioned",
  "credential_generation",
  "created_at",
  "updated_at",
] as const;

const collectionFields = [
  "connector_id",
  "revision",
  "sequence",
  "started_at",
  "completed_at",
  "duration_millis",
  "classification",
  "resource_count",
] as const;

const classifications = [
  "success",
  "timeout",
  "network_failure",
  "tls_verification_failure",
  "policy_denied",
  "authentication_failed",
  "authorization_denied",
  "http_status_failure",
  "invalid_response",
  "resource_limit",
  "credential_unavailable",
  "trust_unavailable",
  "internal_failure",
];

function isObject(
  value: unknown,
): value is Record<string, unknown> {
  return (
    typeof value === "object" &&
    value !== null &&
    !Array.isArray(value)
  );
}

function hasExactFields(
  value: Record<string, unknown>,
  fields: readonly string[],
): boolean {
  return (
    Object.keys(value).length === fields.length &&
    fields.every((field) => Object.hasOwn(value, field))
  );
}

function integer(
  value: unknown,
  min: number,
  max: number,
): value is number {
  return (
    typeof value === "number" &&
    Number.isSafeInteger(value) &&
    value >= min &&
    value <= max
  );
}

function int64(
  value: unknown,
  allowZero = false,
): value is string {
  return (
    typeof value === "string" &&
    value.length >= 1 &&
    value.length <= 19 &&
    !/[^0-9]/.test(value) &&
    (
      value === "0"
        ? allowZero
        : value[0] !== "0"
    ) &&
    BigInt(value) <= MAX_INT64
  );
}

export function isConnectorID(
  value: unknown,
): value is ConnectorID {
  return (
    typeof value === "string" &&
    value.length === 36 &&
    isDeviceID(value)
  );
}

export function isConnectorRevision(
  value: unknown,
): value is ConnectorRevision {
  return int64(value);
}

export const isConnectorAddress =
  isMonitoringAddress;

function timestamp(
  value: unknown,
): number | null {
  if (
    typeof value !== "string" ||
    !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:\.\d{1,3})?Z$/.test(value) ||
    !value.endsWith("Z")
  ) {
    return null;
  }

  const millis = timestampMillis(value, true);

  return millis !== null &&
    millis > 0 &&
    millis <= 253402300799999
      ? millis
      : null;
}

function validName(
  value: unknown,
): value is string {
  return (
    typeof value === "string" &&
    value.length > 0 &&
    !/^\p{White_Space}|\p{White_Space}$/u.test(value) &&
    !/[\p{Cc}\p{Cf}\p{Cs}\p{Zl}\p{Zp}]/u.test(value) &&
    new TextEncoder().encode(value).length <= 128
  );
}

function validServerName(
  value: unknown,
): value is string {
  if (value === "") {
    return true;
  }

  return (
    typeof value === "string" &&
    value.length <= 253 &&
    /[a-z]/.test(value) &&
    value.split(".").every(
      (label) =>
        label.length >= 1 &&
        label.length <= 63 &&
        !label.startsWith("-") &&
        !label.endsWith("-") &&
        !/[^a-z0-9-]/.test(label),
    )
  );
}

function hasValidConfig(
  value: Record<string, unknown>,
): value is Record<string, unknown> & ConnectorConfig {
  return (
    validName(value.name) &&
    value.type === "proxmox" &&
    isConnectorAddress(value.address) &&
    integer(value.port, 1, 65535) &&
    validServerName(value.server_name) &&
    integer(value.interval_seconds, 30, 86400) &&
    integer(value.timeout_seconds, 1, 30) &&
    value.timeout_seconds < value.interval_seconds
  );
}

export function isConnectorConfig(
  value: unknown,
): value is ConnectorConfig {
  return (
    isObject(value) &&
    hasExactFields(value, configFields) &&
    hasValidConfig(value)
  );
}

export function isConnectorUpdateRequest(
  value: unknown,
): value is ConnectorUpdateRequest {
  return (
    isObject(value) &&
    hasExactFields(
      value,
      [...configFields, "expected_revision"],
    ) &&
    hasValidConfig(value) &&
    isConnectorRevision(value.expected_revision)
  );
}

function validTokenID(
  value: unknown,
): boolean {
  if (
    typeof value !== "string" ||
    value.length > 258
  ) {
    return false;
  }

  const parts = value.split(/[@!]/);

  return (
    parts.length === 3 &&
    value === `${parts[0]}@${parts[1]}!${parts[2]}` &&
    parts.every(
      (part, index) =>
        part.length >= 1 &&
        part.length <= (index === 0 ? 128 : 64) &&
        !/[^a-zA-Z0-9._-]/.test(part),
    )
  );
}

function validTokenSecret(
  value: unknown,
): boolean {
  return (
    typeof value === "string" &&
    value.length === 36 &&
    /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/.test(value) &&
    value !== "00000000-0000-0000-0000-000000000000"
  );
}

export function isConnectorCredentialRequest(
  value: unknown,
): value is ConnectorCredentialRequest {
  if (
    !isObject(value) ||
    !hasExactFields(value, [
      ...configFields,
      "expected_revision",
      "token_id",
      "token_secret",
      "trust_mode",
      "ca_bundle",
    ]) ||
    !hasValidConfig(value) ||
    !isConnectorRevision(value.expected_revision) ||
    !validTokenID(value.token_id) ||
    !validTokenSecret(value.token_secret) ||
    typeof value.ca_bundle !== "string"
  ) {
    return false;
  }

  if (value.trust_mode === "system") {
    return value.ca_bundle === "";
  }

  return (
    value.trust_mode === "custom" &&
    value.ca_bundle.length > 0 &&
    new TextEncoder().encode(value.ca_bundle).length <=
      MAX_CONNECTOR_CA_BYTES
  );
}

// Persisted configuration

function hasValidConfiguration(
  value: Record<string, unknown>,
): boolean {
  if (
    !hasValidConfig(value) ||
    !isConnectorID(value.id) ||
    !isConnectorRevision(value.revision) ||
    !int64(value.credential_generation, true) ||
    typeof value.enabled !== "boolean" ||
    typeof value.credentials_provisioned !== "boolean"
  ) {
    return false;
  }

  if (
    value.credentials_provisioned &&
    value.credential_generation === "0"
  ) {
    return false;
  }

  if (value.enabled && !value.credentials_provisioned) {
    return false;
  }

  const created = timestamp(value.created_at);
  const updated = timestamp(value.updated_at);

  return (
    created !== null &&
    updated !== null &&
    updated >= created
  );
}

export function isConnectorConfiguration(
  value: unknown,
): value is ConnectorConfiguration {
  return (
    isObject(value) &&
    hasExactFields(value, configurationFields) &&
    hasValidConfiguration(value)
  );
}

export function isConnectorListResponse(
  value: unknown,
): value is ConnectorListResponse {
  if (
    !isObject(value) ||
    !hasExactFields(value, ["connectors", "total"]) ||
    !Array.isArray(value.connectors) ||
    !integer(value.total, 0, MAX_CONNECTORS) ||
    value.connectors.length !== value.total ||
    !value.connectors.every(isConnectorConfiguration)
  ) {
    return false;
  }

  return new Set(
    value.connectors.map((connector) => connector.id),
  ).size === value.total;
}

// Collection results

export function isConnectorCollection(
  value: unknown,
): value is ConnectorCollection {
  if (
    !isObject(value) ||
    !hasExactFields(value, collectionFields) ||
    !isConnectorID(value.connector_id) ||
    !int64(value.revision) ||
    !int64(value.sequence) ||
    !integer(value.duration_millis, 0, MAX_DURATION_MILLIS) ||
    typeof value.classification !== "string" ||
    !classifications.includes(value.classification)
  ) {
    return false;
  }

  const started = timestamp(value.started_at);
  const completed = timestamp(value.completed_at);

  return (
    started !== null &&
    completed !== null &&
    completed >= started &&
    (
      value.classification === "success"
        ? integer(value.resource_count, 0, MAX_CONNECTOR_RESOURCES)
        : value.resource_count === null
    )
  );
}

export function isConnectorHistoryResponse(
  value: unknown,
  connectorID: ConnectorID,
): value is ConnectorHistoryResponse {
  if (
    !isObject(value) ||
    !hasExactFields(value, ["results"]) ||
    !Array.isArray(value.results) ||
    value.results.length > MAX_CONNECTOR_HISTORY ||
    !value.results.every(isConnectorCollection)
  ) {
    return false;
  }

  let previous: bigint | null = null;

  for (const result of value.results) {
    const sequence = BigInt(result.sequence);

    if (
      result.connector_id !== connectorID ||
      (previous !== null && sequence >= previous)
    ) {
      return false;
    }

    previous = sequence;
  }

  return true;
}

// Normalized resources

function validExternalID(
  value: unknown,
): value is string {
  return (
    typeof value === "string" &&
    value.length >= 1 &&
    value.length <= 256 &&
    !/[^a-zA-Z0-9._/-]/.test(value) &&
    value.split("/").every(
      (part) => part !== "" &&
        part !== "." &&
        part !== "..",
    )
  );
}

const measurementFields = [
  "cpu_utilization",
  "cpu_count",
  "memory_used_bytes",
  "memory_total_bytes",
  "disk_used_bytes",
  "disk_total_bytes",
  "uptime_seconds",
] as const;

export function isConnectorResource(
  value: unknown,
): value is ConnectorResource {
  if (
    !isObject(value) ||
    !hasExactFields(value, [
      "kind",
      "external_id",
      "name",
      "state",
      "node_id",
      "shared_storage",
      "measurements",
    ]) ||
    !validExternalID(value.external_id) ||
    !validName(value.name) ||
    (
      value.node_id !== "" &&
      !validExternalID(value.node_id)
    ) ||
    (
      value.shared_storage !== null &&
      typeof value.shared_storage !== "boolean"
    )
  ) {
    return false;
  }

  switch (value.kind) {
    case "node":
      if (
        value.node_id !== "" ||
        !["unknown", "online", "offline"].includes(
          value.state as string,
        )
      ) {
        return false;
      }
      break;

    case "virtual_machine":
    case "container":
      if (
        !["unknown", "running", "stopped"].includes(
          value.state as string,
        )
      ) {
        return false;
      }
      break;

    case "storage":
      if (
        !["unknown", "available", "unavailable"].includes(
          value.state as string,
        )
      ) {
        return false;
      }
      break;

    default:
      return false;
  }

  if (
    value.kind !== "storage" &&
    value.shared_storage !== null
  ) {
    return false;
  }

  const measurements = value.measurements;

  if (
    !isObject(measurements) ||
    !hasExactFields(measurements, measurementFields)
  ) {
    return false;
  }

  const cpu = measurements.cpu_utilization;

  if (
    cpu !== null &&
    (
      typeof cpu !== "number" ||
      !Number.isFinite(cpu) ||
      cpu < 0 ||
      cpu > 1
    )
  ) {
    return false;
  }

  if (
    measurements.cpu_count !== null &&
    !int64(measurements.cpu_count)
  ) {
    return false;
  }

  for (const field of measurementFields.slice(2)) {
    if (
      measurements[field] !== null &&
      !int64(measurements[field], true)
    ) {
      return false;
    }
  }

  if (
    value.kind === "storage" &&
    (
      measurements.cpu_utilization !== null ||
      measurements.cpu_count !== null ||
      measurements.memory_used_bytes !== null ||
      measurements.memory_total_bytes !== null ||
      measurements.uptime_seconds !== null
    )
  ) {
    return false;
  }

  return true;
}

export function isConnectorSnapshot(
  value: unknown,
): value is ConnectorSnapshot {
  if (
    !isObject(value) ||
    !hasExactFields(value, ["collection", "resources"]) ||
    !isConnectorCollection(value.collection) ||
    value.collection.classification !== "success" ||
    !Array.isArray(value.resources) ||
    value.resources.length > MAX_CONNECTOR_RESOURCES ||
    value.resources.length !== value.collection.resource_count ||
    !value.resources.every(isConnectorResource)
  ) {
    return false;
  }

  return new Set(
    value.resources.map(
      (resource) => `${resource.kind}:${resource.external_id}`,
    ),
  ).size === value.resources.length;
}

// Authoritative observations

export function isConnectorObservation(
  value: unknown,
): value is ConnectorObservation {
  if (
    !isObject(value) ||
    !hasExactFields(value, [
      ...configurationFields,
      "availability",
      "freshness",
      "latest_collection",
      "snapshot",
    ]) ||
    !hasValidConfiguration(value) ||
    !isConnectorRevision(value.revision)
  ) {
    return false;
  }

  const revision = BigInt(value.revision);
  const updatedAt = timestamp(value.updated_at)!;

  const latest = value.latest_collection;
  const snapshot = value.snapshot;

  if (
    latest !== null &&
    (
      !isConnectorCollection(latest) ||
      latest.connector_id !== value.id ||
      BigInt(latest.revision) > revision ||
      (
        latest.revision === value.revision &&
        timestamp(latest.started_at)! < updatedAt
      )
    )
  ) {
    return false;
  }

  const currentResult =
    latest !== null &&
    latest.revision === value.revision;

  const availability =
    !value.enabled
      ? "disabled"
      : !currentResult
        ? "unknown"
        : latest.classification === "success"
          ? "available"
          : "unavailable";

  if (value.availability !== availability) {
    return false;
  }

  if (snapshot === null) {
    return (
      value.freshness === "none" &&
      !(
        currentResult &&
        latest.classification === "success"
      )
    );
  }

  if (
    !value.credentials_provisioned ||
    latest === null ||
    !isConnectorSnapshot(snapshot)
  ) {
    return false;
  }

  const collection = snapshot.collection;

  if (
    collection.connector_id !== value.id ||
    BigInt(collection.revision) > revision ||
    BigInt(collection.revision) > BigInt(latest.revision) ||
    BigInt(collection.sequence) > BigInt(latest.sequence) ||
    (
      collection.revision === value.revision &&
      timestamp(collection.started_at)! < updatedAt
    ) ||
    (
      latest.classification === "success" &&
      collection.sequence !== latest.sequence
    )
  ) {
    return false;
  }

  if (
    collection.sequence === latest.sequence &&
    !collectionFields.every(
      (field) => collection[field] === latest[field],
    )
  ) {
    return false;
  }

  if (!value.enabled) {
    return value.freshness === "inactive";
  }

  if (value.freshness === "fresh") {
    return (
      collection.revision === value.revision &&
      collection.sequence === latest.sequence &&
      latest.classification === "success"
    );
  }

  return value.freshness === "stale";
}