import type {
  Int64String,
  RFC3339Timestamp,
} from "./common";

export type ConnectorID = string;
export type ConnectorRevision = Int64String;
export type ConnectorGeneration = Int64String;
export type ConnectorSequence = Int64String;

export type ConnectorType = "proxmox";

export type ConnectorTrustMode =
  | "system"
  | "custom";

export type ConnectorAvailability =
  | "unknown"
  | "available"
  | "unavailable"
  | "disabled";

export type ConnectorFreshness =
  | "none"
  | "inactive"
  | "stale"
  | "fresh";

export type ConnectorCollectionClassification =
  | "success"
  | "timeout"
  | "network_failure"
  | "tls_verification_failure"
  | "policy_denied"
  | "authentication_failed"
  | "authorization_denied"
  | "http_status_failure"
  | "invalid_response"
  | "resource_limit"
  | "credential_unavailable"
  | "trust_unavailable"
  | "internal_failure";

export type ConnectorResourceKind =
  | "node"
  | "virtual_machine"
  | "container"
  | "storage";

export type ConnectorResourceState =
  | "unknown"
  | "online"
  | "offline"
  | "running"
  | "stopped"
  | "available"
  | "unavailable";

export interface ConnectorConfig {
  name: string;
  type: ConnectorType;
  address: string;
  port: number;
  server_name: string;
  interval_seconds: number;
  timeout_seconds: number;
}

export type ConnectorCreateRequest =
  ConnectorConfig;

export interface ConnectorUpdateRequest
  extends ConnectorConfig {
  expected_revision: ConnectorRevision;
}

export interface ConnectorRevisionRequest {
  expected_revision: ConnectorRevision;
}

/**
 * Write-only credential submission.
 * Never persist in browser storage or query caches.
 */
export interface ConnectorCredentialRequest
  extends ConnectorUpdateRequest {
  token_id: string;
  token_secret: string;
  trust_mode: ConnectorTrustMode;
  ca_bundle: string;
}

export interface ConnectorConfiguration
  extends ConnectorConfig {
  id: ConnectorID;
  revision: ConnectorRevision;

  enabled: boolean;

  credentials_provisioned: boolean;
  credential_generation: ConnectorGeneration;

  created_at: RFC3339Timestamp;
  updated_at: RFC3339Timestamp;
}

export interface ConnectorListResponse {
  connectors: ConnectorConfiguration[];
  total: number;
}

export interface ConnectorCollection {
  connector_id: ConnectorID;
  revision: ConnectorRevision;
  sequence: ConnectorSequence;

  started_at: RFC3339Timestamp;
  completed_at: RFC3339Timestamp;

  duration_millis: number;

  classification: ConnectorCollectionClassification;

  resource_count: number | null;
}

export interface ConnectorHistoryResponse {
  results: ConnectorCollection[];
}

export interface ConnectorResourceMeasurements {
  cpu_utilization: number | null;
  cpu_count: Int64String | null;

  memory_used_bytes: Int64String | null;
  memory_total_bytes: Int64String | null;

  disk_used_bytes: Int64String | null;
  disk_total_bytes: Int64String | null;

  uptime_seconds: Int64String | null;
}

export interface ConnectorResource {
  kind: ConnectorResourceKind;
  external_id: string;
  name: string;
  state: ConnectorResourceState;
  node_id: string;

  shared_storage: boolean | null;

  measurements: ConnectorResourceMeasurements;
}

export interface ConnectorSnapshot {
  collection: ConnectorCollection;
  resources: ConnectorResource[];
}

export interface ConnectorObservation
  extends ConnectorConfiguration {
  availability: ConnectorAvailability;
  freshness: ConnectorFreshness;

  latest_collection: ConnectorCollection | null;
  snapshot: ConnectorSnapshot | null;
}