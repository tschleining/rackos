
export type * from "./common";
export type * from "./appliance";
export type * from "./devices";
export type * from "./inventory";
export type * from "./performance";
export type * from "./authentication";
export type * from "./enrollment";
export type * from "./monitoring";

export {
  APIError,
} from "./errors";

export type {
  APIErrorKind,
} from "./errors";

export {
  RackOSAPIClient,
} from "./client";

export type {
  APIClientOptions,
  RequestOptions,
  HistoryRangeOptions,
  PerformanceHistoryRange,
} from "./client";

export {
  isDeviceID,
} from "./validation";

export {
  isEnrollmentID,
} from "./enrollment-validation";

export {
  isMonitoringCheckID,
  isMonitoringRevision,
  isMonitoringAddress,
  isMonitoringCheckConfig,
  MAX_MONITORING_CHECKS,
  DEFAULT_MONITORING_HISTORY_LIMIT,
  MAX_MONITORING_HISTORY_LIMIT,
} from "./monitoring-validation";

export type * from "./connectors";

export {
  isConnectorID,
  isConnectorRevision,
  isConnectorAddress,
  isConnectorConfig,
  isConnectorUpdateRequest,
  isConnectorCredentialRequest,
  isConnectorConfiguration,
  isConnectorListResponse,
  isConnectorCollection,
  isConnectorHistoryResponse,
  isConnectorResource,
  isConnectorSnapshot,
  isConnectorObservation,
  MAX_CONNECTORS,
  MAX_CONNECTOR_HISTORY,
  MAX_CONNECTOR_RESOURCES,
  MAX_CONNECTOR_CA_BYTES,
} from "./connector-validation";

export type * from "./discovery";

export {
  MAX_DISCOVERY_JOBS,
  isDiscoveryJobID,
  isDiscoveryNetwork,
  isDiscoveryJob,
  isDiscoveryJobList,
  isDiscoveryResult,
  isDiscoveryJobDetail,
  isDiscoveryCancellation,
} from "./discovery-validation";