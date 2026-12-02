
import type {
  Int64String,
  RFC3339Timestamp,
} from "./common";

export type MonitoringCheckID = string;
export type MonitoringResultID = string;

export type MonitoringRevision = Int64String;
export type MonitoringSequence = Int64String;

/**
 * Opaque continuation cursor returned by the appliance.
 *
 * Clients must not construct or modify cursors.
 */
export type MonitoringHistoryCursor = string;

export type MonitoringCheckType =
  | "tcp"
  | "http"
  | "https";

export type MonitoringHealthState =
  | "unknown"
  | "healthy"
  | "unhealthy"
  | "disabled";

export type MonitoringResultClassification =
  | "success"
  | "connection_refused"
  | "timeout"
  | "network_failure"
  | "http_status_failure"
  | "tls_verification_failure"
  | "policy_denied"
  | "internal_failure";

/**
 * Administrator-controlled monitoring configuration.
 *
 * Enabled state is deliberately excluded because
 * activation and deactivation are separate operations.
 */
export interface MonitoringCheckConfig {
  name: string;
  type: MonitoringCheckType;

  address: string;
  port: number;

  path: string;
  server_name: string;

  interval_seconds: number;
  timeout_seconds: number;
}

export type MonitoringCreateRequest =
  MonitoringCheckConfig;

export interface MonitoringUpdateRequest
  extends MonitoringCheckConfig {
  expected_revision: MonitoringRevision;
}

export interface MonitoringRevisionRequest {
  expected_revision: MonitoringRevision;
}

/**
 * Persisted outcome of a monitoring execution.
 *
 * Duration is the appliance's monotonic measurement,
 * not a subtraction of wall-clock timestamps.
 */
export interface MonitoringResult {
  id: MonitoringResultID;
  check_id: MonitoringCheckID;

  revision: MonitoringRevision;
  sequence: MonitoringSequence;

  started_at: RFC3339Timestamp;
  completed_at: RFC3339Timestamp;

  duration_millis: number;

  classification: MonitoringResultClassification;

  http_status: number | null;
}

/**
 * Authoritative current configuration and health.
 *
 * The latest result, when available, belongs to
 * the current configuration revision.
 */
export interface MonitoringCheckStatus
  extends MonitoringCheckConfig {
  id: MonitoringCheckID;
  revision: MonitoringRevision;

  enabled: boolean;

  created_at: RFC3339Timestamp;
  updated_at: RFC3339Timestamp;

  state: MonitoringHealthState;

  latest_result: MonitoringResult | null;
}

export interface MonitoringListResponse {
  checks: MonitoringCheckStatus[];
  total: number;
}

export interface MonitoringHistoryQuery {
  limit?: number;
  cursor?: MonitoringHistoryCursor;
}

export interface MonitoringHistoryResponse {
  results: MonitoringResult[];
  next_cursor: MonitoringHistoryCursor | null;
}
