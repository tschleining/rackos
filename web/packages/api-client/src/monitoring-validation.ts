
import type {
  MonitoringCheckConfig,
  MonitoringCheckID,
  MonitoringCheckStatus,
  MonitoringCheckType,
  MonitoringHealthState,
  MonitoringHistoryCursor,
  MonitoringHistoryQuery,
  MonitoringHistoryResponse,
  MonitoringListResponse,
  MonitoringResult,
  MonitoringResultClassification,
  MonitoringRevision,
  MonitoringSequence,
  MonitoringUpdateRequest,
} from "./monitoring";

import {
  isDeviceID,
  timestampMillis,
} from "./validation";

export const MAX_MONITORING_CHECKS = 128;

export const DEFAULT_MONITORING_HISTORY_LIMIT = 50;
export const MAX_MONITORING_HISTORY_LIMIT = 100;

const MAX_INT64 = 9223372036854775807n;

const MAX_DURATION_MILLIS = 9_223_372_036_854;

const MAX_MONITORING_CURSOR_LENGTH = 512;

const configFields = [
  "name",
  "type",
  "address",
  "port",
  "path",
  "server_name",
  "interval_seconds",
  "timeout_seconds",
] as const;

const statusFields = [
  ...configFields,
  "id",
  "revision",
  "enabled",
  "created_at",
  "updated_at",
  "state",
  "latest_result",
] as const;

const resultFields = [
  "id",
  "check_id",
  "revision",
  "sequence",
  "started_at",
  "completed_at",
  "duration_millis",
  "classification",
  "http_status",
] as const;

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
    fields.every(
      (field) => Object.hasOwn(value, field),
    )
  );
}

function isIntegerInRange(
  value: unknown,
  minimum: number,
  maximum: number,
): value is number {
  return (
    typeof value === "number" &&
    Number.isSafeInteger(value) &&
    value >= minimum &&
    value <= maximum
  );
}

export function isMonitoringCheckID(
  value: unknown,
): value is MonitoringCheckID {
  return (
    typeof value === "string" &&
    value.length === 36 &&
    isDeviceID(value)
  );
}

function isPositiveInt64(
  value: unknown,
): value is string {
  return (
    typeof value === "string" &&
    value.length >= 1 &&
    value.length <= 19 &&
    value[0] !== "0" &&
    !/[^0-9]/.test(value) &&
    BigInt(value) <= MAX_INT64
  );
}

export function isMonitoringRevision(
  value: unknown,
): value is MonitoringRevision {
  return isPositiveInt64(value);
}

export function isMonitoringSequence(
  value: unknown,
): value is MonitoringSequence {
  return isPositiveInt64(value);
}

export function isMonitoringCheckType(
  value: unknown,
): value is MonitoringCheckType {
  return (
    value === "tcp" ||
    value === "http" ||
    value === "https"
  );
}

export function isMonitoringHealthState(
  value: unknown,
): value is MonitoringHealthState {
  switch (value) {
    case "unknown":
    case "healthy":
    case "unhealthy":
    case "disabled":
      return true;

    default:
      return false;
  }
}

export function isMonitoringResultClassification(
  value: unknown,
): value is MonitoringResultClassification {
  switch (value) {
    case "success":
    case "connection_refused":
    case "timeout":
    case "network_failure":
    case "http_status_failure":
    case "tls_verification_failure":
    case "policy_denied":
    case "internal_failure":
      return true;

    default:
      return false;
  }
}

function monitoringTimestamp(
  value: unknown,
): number | null {
  if (
    typeof value !== "string" ||
    !value.endsWith("Z") ||
    !/^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(?:\.[0-9]{1,3})?Z$/.test(
      value,
    )
  ) {
    return null;
  }

  const millis = timestampMillis(
    value,
    true,
  );

  return millis !== null && millis > 0
    ? millis
    : null;
}

// Configuration validation

function validMonitoringName(
  value: unknown,
): value is string {
  return (
    typeof value === "string" &&
    value.length > 0 &&
    !/^\p{White_Space}|\p{White_Space}$/u.test(
      value,
    ) &&
    !/[\p{Cc}\p{Cf}\p{Cs}\p{Zl}\p{Zp}]/u.test(
      value,
    ) &&
    new TextEncoder().encode(value).length <= 128
  );
}

/**
 * Validate address syntax only.
 *
 * Destination authorization remains the appliance's
 * responsibility.
 */
export function isMonitoringAddress(
  value: unknown,
): value is string {
  if (typeof value !== "string") {
    return false;
  }

  const parts = value.split(".");

  if (parts.length !== 4) {
    return false;
  }

  for (const part of parts) {
    if (
      part.length < 1 ||
      part.length > 3 ||
      /[^0-9]/.test(part) ||
      (part.length > 1 && part[0] === "0") ||
      Number(part) > 255
    ) {
      return false;
    }
  }

  const first = Number(parts[0]);
  const second = Number(parts[1]);

  return (
    first === 10 ||
    (
      first === 172 &&
      second >= 16 &&
      second <= 31
    ) ||
    (
      first === 192 &&
      second === 168
    )
  );
}

function validMonitoringHTTPPath(
  value: unknown,
): value is string {
  if (
    typeof value !== "string" ||
    value.length < 1 ||
    value.length > 1024 ||
    !value.startsWith("/") ||
    value.includes("//") ||
    /[^a-zA-Z0-9/._~-]/.test(value)
  ) {
    return false;
  }

  return value.split("/").every(
    (segment) =>
      segment !== "." &&
      segment !== "..",
  );
}

function validMonitoringServerName(
  value: unknown,
): value is string {
  if (
    typeof value !== "string" ||
    value.length < 1 ||
    value.length > 253 ||
    !/[a-z]/.test(value)
  ) {
    return false;
  }

  return value.split(".").every(
    (label) =>
      label.length >= 1 &&
      label.length <= 63 &&
      !label.startsWith("-") &&
      !label.endsWith("-") &&
      !/[^a-z0-9-]/.test(label),
  );
}

function hasValidConfigFields(
  value: Record<string, unknown>,
): value is Record<string, unknown> &
  MonitoringCheckConfig {
  if (
    !validMonitoringName(value.name) ||
    !isMonitoringCheckType(value.type) ||
    !isMonitoringAddress(value.address) ||
    !isIntegerInRange(value.port, 1, 65535) ||
    !isIntegerInRange(
      value.interval_seconds,
      30,
      86400,
    ) ||
    !isIntegerInRange(
      value.timeout_seconds,
      1,
      10,
    ) ||
    value.timeout_seconds >= value.interval_seconds ||
    typeof value.path !== "string" ||
    typeof value.server_name !== "string"
  ) {
    return false;
  }

  switch (value.type) {
    case "tcp":
      return (
        value.path === "" &&
        value.server_name === ""
      );

    case "http":
      return (
        validMonitoringHTTPPath(value.path) &&
        value.server_name === ""
      );

    case "https":
      return (
        validMonitoringHTTPPath(value.path) &&
        (
          value.server_name === "" ||
          validMonitoringServerName(
            value.server_name,
          )
        )
      );
  }
}

export function isMonitoringCheckConfig(
  value: unknown,
): value is MonitoringCheckConfig {
  return (
    isObject(value) &&
    hasExactFields(value, configFields) &&
    hasValidConfigFields(value)
  );
}

export function isMonitoringUpdateRequest(
  value: unknown,
): value is MonitoringUpdateRequest {
  return (
    isObject(value) &&
    hasExactFields(
      value,
      [...configFields, "expected_revision"],
    ) &&
    hasValidConfigFields(value) &&
    isMonitoringRevision(
      value.expected_revision,
    )
  );
}

// Execution result validation

export function isMonitoringResult(
  value: unknown,
): value is MonitoringResult {
  if (
    !isObject(value) ||
    !hasExactFields(value, resultFields) ||
    !isMonitoringCheckID(value.id) ||
    !isMonitoringCheckID(value.check_id) ||
    !isMonitoringRevision(value.revision) ||
    !isMonitoringSequence(value.sequence) ||
    !isIntegerInRange(
      value.duration_millis,
      0,
      MAX_DURATION_MILLIS,
    ) ||
    !isMonitoringResultClassification(
      value.classification,
    )
  ) {
    return false;
  }

  const started = monitoringTimestamp(
    value.started_at,
  );

  const completed = monitoringTimestamp(
    value.completed_at,
  );

  if (
    started === null ||
    completed === null ||
    completed < started
  ) {
    return false;
  }

  const status = value.http_status;

  if (
    status !== null &&
    !isIntegerInRange(status, 100, 599)
  ) {
    return false;
  }

  switch (value.classification) {
    case "success":
      return (
        status === null ||
        (status >= 200 && status <= 299)
      );

    case "http_status_failure":
      return (
        status !== null &&
        (status < 200 || status > 299)
      );

    default:
      return status === null;
  }
}

function resultMatchesProtocol(
  result: MonitoringResult,
  type: MonitoringCheckType,
): boolean {
  switch (type) {
    case "tcp":
      return (
        result.http_status === null &&
        result.classification !==
          "http_status_failure" &&
        result.classification !==
          "tls_verification_failure"
      );

    case "http":
      return (
        result.classification !==
          "tls_verification_failure" &&
        (
          result.classification !== "success" ||
          result.http_status !== null
        )
      );

    case "https":
      return (
        result.classification !== "success" ||
        result.http_status !== null
      );
  }
}

// Current status validation

export function isMonitoringCheckStatus(
  value: unknown,
): value is MonitoringCheckStatus {
  if (
    !isObject(value) ||
    !hasExactFields(value, statusFields) ||
    !hasValidConfigFields(value) ||
    !isMonitoringCheckID(value.id) ||
    !isMonitoringRevision(value.revision) ||
    typeof value.enabled !== "boolean" ||
    !isMonitoringHealthState(value.state)
  ) {
    return false;
  }

  const created = monitoringTimestamp(
    value.created_at,
  );

  const updated = monitoringTimestamp(
    value.updated_at,
  );

  if (
    created === null ||
    updated === null ||
    updated < created
  ) {
    return false;
  }

  if (
    value.enabled ===
      (value.state === "disabled")
  ) {
    return false;
  }

  const latest = value.latest_result;

  if (latest === null) {
    return (
      value.state === "unknown" ||
      value.state === "disabled"
    );
  }

  if (
    !isMonitoringResult(latest) ||
    latest.check_id !== value.id ||
    latest.revision !== value.revision ||
    !resultMatchesProtocol(latest, value.type)
  ) {
    return false;
  }

  const started = monitoringTimestamp(
    latest.started_at,
  );

  if (
    started === null ||
    started < updated
  ) {
    return false;
  }

  if (value.state === "healthy") {
    return latest.classification === "success";
  }

  if (value.state === "unhealthy") {
    switch (latest.classification) {
      case "connection_refused":
      case "timeout":
      case "network_failure":
      case "http_status_failure":
      case "tls_verification_failure":
        return true;

      default:
        return false;
    }
  }

  // Unknown health may include stale results.
  // Do not recalculate freshness from browser time.
  return true;
}

export function isMonitoringListResponse(
  value: unknown,
): value is MonitoringListResponse {
  if (
    !isObject(value) ||
    !hasExactFields(
      value,
      ["checks", "total"],
    ) ||
    !Array.isArray(value.checks) ||
    !isIntegerInRange(
      value.total,
      0,
      MAX_MONITORING_CHECKS,
    ) ||
    value.total !== value.checks.length
  ) {
    return false;
  }

  const seen = new Set<string>();

  let previous:
    | { millis: number; id: string }
    | undefined;

  for (const check of value.checks) {
    if (
      !isMonitoringCheckStatus(check) ||
      seen.has(check.id)
    ) {
      return false;
    }

    const millis = monitoringTimestamp(
      check.created_at,
    );

    if (millis === null) {
      return false;
    }

    // Collection ordering is ascending creation
    // timestamp with ascending ID as a tie-breaker.
    if (
      previous !== undefined &&
      (
        millis < previous.millis ||
        (
          millis === previous.millis &&
          check.id <= previous.id
        )
      )
    ) {
      return false;
    }

    seen.add(check.id);

    previous = {
      millis,
      id: check.id,
    };
  }

  return true;
}

// History validation

export function isMonitoringHistoryCursor(
  value: unknown,
): value is MonitoringHistoryCursor {
  return (
    typeof value === "string" &&
    value.length >= 1 &&
    value.length <= MAX_MONITORING_CURSOR_LENGTH &&
    value.length % 4 !== 1 &&
    !/[^A-Za-z0-9_-]/.test(value)
  );
}

export function isMonitoringHistoryQuery(
  value: unknown,
): value is MonitoringHistoryQuery {
  if (
    !isObject(value) ||
    !Object.keys(value).every(
      (key) => key === "limit" || key === "cursor",
    )
  ) {
    return false;
  }

  return (
    (
      value.limit === undefined ||
      isIntegerInRange(
        value.limit,
        1,
        MAX_MONITORING_HISTORY_LIMIT,
      )
    ) &&
    (
      value.cursor === undefined ||
      isMonitoringHistoryCursor(value.cursor)
    )
  );
}

export function isMonitoringHistoryResponse(
  value: unknown,
  checkID: MonitoringCheckID,
  query: MonitoringHistoryQuery = {},
): value is MonitoringHistoryResponse {
  if (
    !isMonitoringCheckID(checkID) ||
    !isMonitoringHistoryQuery(query) ||
    !isObject(value) ||
    !hasExactFields(
      value,
      ["results", "next_cursor"],
    ) ||
    !Array.isArray(value.results)
  ) {
    return false;
  }

  const limit =
    query.limit ??
    DEFAULT_MONITORING_HISTORY_LIMIT;

  if (value.results.length > limit) {
    return false;
  }

  const next = value.next_cursor;

  if (
    next !== null &&
    (
      !isMonitoringHistoryCursor(next) ||
      value.results.length !== limit ||
      next === query.cursor
    )
  ) {
    return false;
  }

  const seen = new Set<string>();

  let previous: bigint | undefined;

  for (const result of value.results) {
    if (
      !isMonitoringResult(result) ||
      result.check_id !== checkID ||
      seen.has(result.id)
    ) {
      return false;
    }

    const sequence = BigInt(
      result.sequence,
    );

    if (
      previous !== undefined &&
      sequence >= previous
    ) {
      return false;
    }

    seen.add(result.id);
    previous = sequence;
  }

  return true;
}
