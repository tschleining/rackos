import type {
  AdministratorSession,
  ApplianceHealthResponse,
  ApplianceReadinessResponse,
  ApplianceVersionResponse,
  Device,
  DeviceID,
  DeviceListResponse,
  DeviceSummaryResponse,
  HardwareInventory,
  HistoryCursor,
  LoginCredentials,
  PerformanceHistoryQuery,
  PerformanceHistoryResponse,
  PerformanceRecord,
} from "./index";

import type {
  Enrollment,
  EnrollmentID,
  EnrollmentListResponse,
  EnrollmentQuery,
} from "./enrollment";

import { APIError } from "./errors";

import {
  isEnrollment,
  isEnrollmentCursor,
  isEnrollmentID,
  isEnrollmentPage,
  isEnrollmentState,
  MAX_ENROLLMENT_LIMIT,
} from "./enrollment-validation";

import {
  isAdministratorSession,
  isDevice,
  isDeviceID,
  isDeviceList,
  isDeviceSummary,
  isErrorResponse,
  isHardwareInventory,
  isHealthResponse,
  isHistoryCursor,
  isPerformanceHistory,
  isPerformanceRecord,
  isReadinessResponse,
  isVersionResponse,
  timestampMillis,
} from "./validation";

import type {
  MonitoringCheckID,
  MonitoringCheckStatus,
  MonitoringHistoryQuery,
  MonitoringHistoryResponse,
  MonitoringListResponse,
  MonitoringCheckConfig,
  MonitoringCreateRequest,
  MonitoringUpdateRequest,
  MonitoringRevision,
} from "./monitoring";

import {
  isMonitoringCheckID,
  isMonitoringCheckStatus,
  isMonitoringHistoryQuery,
  isMonitoringHistoryResponse,
  isMonitoringListResponse,
  isMonitoringCheckConfig,
  isMonitoringUpdateRequest,
  isMonitoringRevision,
} from "./monitoring-validation";

import type {
  ConnectorID,
  ConnectorRevision,
  ConnectorConfig,
  ConnectorCreateRequest,
  ConnectorUpdateRequest,
  ConnectorCredentialRequest,
  ConnectorConfiguration,
  ConnectorListResponse,
  ConnectorObservation,
  ConnectorHistoryResponse,
} from "./connectors";

import {
  isConnectorID,
  isConnectorRevision,
  isConnectorConfig,
  isConnectorUpdateRequest,
  isConnectorCredentialRequest,
  isConnectorConfiguration,
  isConnectorListResponse,
  isConnectorObservation,
  isConnectorHistoryResponse,
} from "./connector-validation";

import type {
  DiscoveryJobID,
  DiscoveryJob,
  DiscoveryJobDetail,
  DiscoveryJobList,
  DiscoveryCancellation,
} from "./discovery";

import {
  isDiscoveryJobID,
  isDiscoveryNetwork,
  isDiscoveryJob,
  isDiscoveryJobDetail,
  isDiscoveryJobList,
  isDiscoveryCancellation,
} from "./discovery-validation";

const DEFAULT_TIMEOUT_MS = 10000;
const DEFAULT_HISTORY_LIMIT = 10;
const MAX_HISTORY_LIMIT = 25;
const DEFAULT_HISTORY_PAGES = 4;
const MAX_HISTORY_PAGES = 10;

export interface APIClientOptions {
  fetch?: typeof fetch;
  timeoutMs?: number;

  /** Include browser session cookies in ordinary management requests. */
  authenticatedManagement?: boolean;

  /** Capture a session-scoped observer when a protected request begins. */
  captureManagementUnauthorized?: () => (() => void) | undefined;
}

export interface RequestOptions {
  signal?: AbortSignal;
}

export interface HistoryRangeOptions extends RequestOptions {
  maxPages?: number;
}

export interface PerformanceHistoryRange {
  samples: PerformanceRecord[];
  pagesFetched: number;
  hasMore: boolean;
  nextCursor: HistoryCursor | null;
}

type ResponseGuard<T> = (value: unknown, status: number) => value is T;

interface RequestPolicy {
  method?: "GET" | "POST" | "PUT" | "DELETE";
  authentication?: boolean;
  protectedManagement?: boolean;
  body?: string;
}

function parseRetryAfter(value: string | null): number | null {
  if (value === null || !/^[0-9]+$/.test(value)) {
    return null;
  }

  const seconds = Number(value);

  if (!Number.isSafeInteger(seconds) || seconds < 0) {
    return null;
  }

  return seconds;
}

function invalidRequest(message: string): APIError {
  return new APIError("invalid-request", message);
}

function validateDeviceID(deviceID: DeviceID): void {
  if (!isDeviceID(deviceID)) {
    throw invalidRequest("Invalid device ID");
  }
}

function devicePath(deviceID: DeviceID): string {
  validateDeviceID(deviceID);
  return `/api/v1/devices/${deviceID}`;
}

function buildHistoryQuery(query: PerformanceHistoryQuery): string {
  const parameters = new URLSearchParams();
  let fromMillis: number | null = null;
  let toMillis: number | null = null;

  if (query.from !== undefined) {
    fromMillis = timestampMillis(query.from, true);

    if (fromMillis === null) {
      throw invalidRequest("Invalid history lower time bound");
    }

    parameters.set("from", query.from);
  }

  if (query.to !== undefined) {
    toMillis = timestampMillis(query.to, true);

    if (toMillis === null) {
      throw invalidRequest("Invalid history upper time bound");
    }

    parameters.set("to", query.to);
  }

  if (
    fromMillis !== null &&
    toMillis !== null &&
    fromMillis >= toMillis
  ) {
    throw invalidRequest(
      "History lower bound must precede upper bound",
    );
  }

  if (query.limit !== undefined) {
    if (
      !Number.isInteger(query.limit) ||
      query.limit < 1 ||
      query.limit > MAX_HISTORY_LIMIT
    ) {
      throw invalidRequest(
        "History page limit must be between 1 and 25",
      );
    }

    parameters.set("limit", String(query.limit));
  }

  if (query.cursor !== undefined) {
    if (!isHistoryCursor(query.cursor)) {
      throw invalidRequest("Invalid history cursor");
    }

    parameters.set("cursor", query.cursor);
  }

  const encoded = parameters.toString();

  return encoded ? `?${encoded}` : "";
}

function enrollmentPath(
  enrollmentID: EnrollmentID,
): string {
  if (!isEnrollmentID(enrollmentID)) {
    throw invalidRequest("Invalid enrollment ID");
  }

  return `/api/v1/enrollments/${enrollmentID}`;
}

function buildEnrollmentQuery(
  query: EnrollmentQuery,
): string {
  const parameters = new URLSearchParams();

  if (query.state !== undefined) {
    if (!isEnrollmentState(query.state)) {
      throw invalidRequest("Invalid enrollment state");
    }

    parameters.set("state", query.state);
  }

  if (query.limit !== undefined) {
    if (
      !Number.isInteger(query.limit) ||
      query.limit < 1 ||
      query.limit > MAX_ENROLLMENT_LIMIT
    ) {
      throw invalidRequest(
        "Enrollment page limit must be between 1 and 100",
      );
    }

    parameters.set("limit", String(query.limit));
  }

  if (query.cursor !== undefined) {
    if (!isEnrollmentCursor(query.cursor)) {
      throw invalidRequest(
        "Invalid enrollment continuation cursor",
      );
    }

    parameters.set("cursor", query.cursor);
  }

  const encoded = parameters.toString();

  return encoded ? `?${encoded}` : "";
}


const MONITORING_CHECKS_PATH =
  "/api/v1/monitoring/checks";

function monitoringCheckPath(
  checkID: MonitoringCheckID,
): string {
  if (!isMonitoringCheckID(checkID)) {
    throw invalidRequest(
      "Invalid monitoring check ID",
    );
  }

  return `${MONITORING_CHECKS_PATH}/${checkID}`;
}

function buildMonitoringHistoryQuery(
  query: MonitoringHistoryQuery,
): string {
  if (!isMonitoringHistoryQuery(query)) {
    throw invalidRequest(
      "Invalid monitoring history query",
    );
  }

  const parameters = new URLSearchParams();

  if (query.limit !== undefined) {
    parameters.set(
      "limit",
      String(query.limit),
    );
  }

  if (query.cursor !== undefined) {
    parameters.set(
      "cursor",
      query.cursor,
    );
  }

  const encoded = parameters.toString();

  return encoded ? `?${encoded}` : "";
}


/**
 * Capture only the supported configuration fields.
 *
 * Do not serialize the caller's original object or
 * retain a mutable reference during the request.
 */
function snapshotMonitoringConfig(
  config: MonitoringCheckConfig,
): MonitoringCheckConfig {
  return {
    name: config.name,
    type: config.type,

    address: config.address,
    port: config.port,

    path: config.path,
    server_name: config.server_name,

    interval_seconds: config.interval_seconds,
    timeout_seconds: config.timeout_seconds,
  };
}

function monitoringConfigMatches(
  status: MonitoringCheckStatus,
  expected: MonitoringCheckConfig,
): boolean {
  return (
    status.name === expected.name &&
    status.type === expected.type &&
    status.address === expected.address &&
    status.port === expected.port &&
    status.path === expected.path &&
    status.server_name === expected.server_name &&
    status.interval_seconds ===
      expected.interval_seconds &&
    status.timeout_seconds ===
      expected.timeout_seconds
  );
}

function validateMonitoringRevision(
  revision: MonitoringRevision,
): void {
  if (!isMonitoringRevision(revision)) {
    throw invalidRequest(
      "Invalid monitoring configuration revision",
    );
  }
}

/**
 * A committed mutation either preserves the revision
 * for an authorized no-op or advances it exactly once.
 *
 * Never convert revisions to JavaScript numbers.
 */
function validMonitoringMutationRevision(
  actual: MonitoringRevision,
  expected: MonitoringRevision,
): boolean {
  if (
    !isMonitoringRevision(actual) ||
    !isMonitoringRevision(expected)
  ) {
    return false;
  }

  const previous = BigInt(expected);
  const current = BigInt(actual);

  return (
    current === previous ||
    current === previous + 1n
  );
}

function isMissingMeasurement(
  error: unknown,
  expectedMessage: string,
): boolean {
  return (
    error instanceof APIError &&
    error.kind === "http" &&
    error.status === 404 &&
    error.serverMessage === expectedMessage
  );
}

function isPublicManagementPath(path: string): boolean {
  return (
    path === "/healthz" ||
    path === "/readyz" ||
    path === "/api/v1/version"
  );
}

/** Authentication observers must not replace the original request error. */
function notifyManagementUnauthorized(
  notify: (() => void) | undefined,
): void {
  try {
    notify?.();
  } catch {
    // Preserve the original HTTP failure.
  }
}

const CONNECTORS_PATH = "/api/v1/connectors";

function connectorPath(
  id: ConnectorID,
): string {
  if (!isConnectorID(id)) {
    throw invalidRequest("Invalid connector ID");
  }

  return `${CONNECTORS_PATH}/${id}`;
}

function validateConnectorRevision(
  revision: ConnectorRevision,
): void {
  if (!isConnectorRevision(revision)) {
    throw invalidRequest(
      "Invalid connector configuration revision",
    );
  }
}

function snapshotConnectorConfig(
  config: ConnectorConfig,
): ConnectorConfig {
  return {
    name: config.name,
    type: config.type,
    address: config.address,
    port: config.port,
    server_name: config.server_name,
    interval_seconds: config.interval_seconds,
    timeout_seconds: config.timeout_seconds,
  };
}

function connectorConfigMatches(
  actual: ConnectorConfiguration,
  expected: ConnectorConfig,
): boolean {
  return (
    actual.name === expected.name &&
    actual.type === expected.type &&
    actual.address === expected.address &&
    actual.port === expected.port &&
    actual.server_name === expected.server_name &&
    actual.interval_seconds === expected.interval_seconds &&
    actual.timeout_seconds === expected.timeout_seconds
  );
}

function validConnectorMutationRevision(
  actual: ConnectorRevision,
  expected: ConnectorRevision,
): boolean {
  const previous = BigInt(expected);
  const current = BigInt(actual);

  return (
    current === previous ||
    current === previous + 1n
  );
}

const DISCOVERY_JOBS_PATH =
  "/api/v1/discovery/jobs";

function discoveryJobPath(
  id: DiscoveryJobID,
): string {
  if (!isDiscoveryJobID(id)) {
    throw invalidRequest(
      "Invalid discovery job ID",
    );
  }

  return `${DISCOVERY_JOBS_PATH}/${id}`;
}

/**
 * Same-origin RackOS management and administrator authentication API client.
 * Authentication tokens are managed exclusively by the browser's HttpOnly
 * cookie mechanism.
 */
export class RackOSAPIClient {
  private readonly fetcher: typeof fetch;
  private readonly timeoutMs: number;
  private readonly authenticatedManagement: boolean;
  private readonly captureManagementUnauthorized:
    APIClientOptions["captureManagementUnauthorized"];

  constructor(options: APIClientOptions = {}) {
    const timeoutMs = options.timeoutMs ?? DEFAULT_TIMEOUT_MS;

    if (
      !Number.isInteger(timeoutMs) ||
      timeoutMs < 1 ||
      timeoutMs > 60000
    ) {
      throw invalidRequest(
        "Request timeout must be between 1 and 60000 milliseconds",
      );
    }

    this.timeoutMs = timeoutMs;

    this.authenticatedManagement =
      options.authenticatedManagement === true;

    this.captureManagementUnauthorized =
      options.captureManagementUnauthorized;

    this.fetcher =
      options.fetch ?? globalThis.fetch.bind(globalThis);
  }

  // Infrastructure discovery

listDiscoveryJobs(
  options: RequestOptions = {},
): Promise<DiscoveryJobList> {
  return this.request(
    DISCOVERY_JOBS_PATH,
    isDiscoveryJobList,
    options,
    [200],
    { protectedManagement: true },
  );
}

async getDiscoveryJob(
  id: DiscoveryJobID,
  options: RequestOptions = {},
): Promise<DiscoveryJobDetail> {
  return this.request(
    discoveryJobPath(id),

    (value): value is DiscoveryJobDetail =>
      isDiscoveryJobDetail(value) &&
      value.id === id,

    options,
    [200],
    { protectedManagement: true },
  );
}

async startDiscovery(
  network: string,
  options: RequestOptions = {},
): Promise<DiscoveryJob> {
  if (!isDiscoveryNetwork(network)) {
    throw invalidRequest(
      "Invalid discovery network",
    );
  }

  return this.request(
    DISCOVERY_JOBS_PATH,

    (value): value is DiscoveryJob =>
      isDiscoveryJob(value) &&
      value.state === "running" &&
      value.network === network,

    options,
    [202],
    {
      method: "POST",
      protectedManagement: true,
      body: JSON.stringify({ network }),
    },
  );
}

async cancelDiscovery(
  id: DiscoveryJobID,
  options: RequestOptions = {},
): Promise<DiscoveryCancellation> {
  return this.request(
    `${discoveryJobPath(id)}/cancel`,
    isDiscoveryCancellation,
    options,
    [202],
    {
      method: "POST",
      protectedManagement: true,
      body: "{}",
    },
  );
}

  /**
   * Execute and validate a same-origin request.
   *
   * Cancellation and timeout protection remain active
   * until the response body is consumed.
   *
   * Administrative mutations are never automatically
   * retried.
   */
  private async request<T>(
    path: string,
    validate: ResponseGuard<T>,
    options: RequestOptions = {},
    acceptedStatuses: readonly number[] = [200],
    policy: RequestPolicy = {},
  ): Promise<T> {
    const callerSignal = options.signal;

    if (callerSignal?.aborted) {
      throw new APIError(
        "cancelled",
        "Request cancelled",
      );
    }

    const authenticated =
      policy.authentication === true;

    const protectedManagement =
      policy.protectedManagement === true;

    const includeCredentials =
      authenticated ||
      protectedManagement ||
      this.authenticatedManagement;

    // Do not transmit credentials through a plaintext
    // browser origin. The backend independently
    // enforces HTTPS.
    if (
      includeCredentials &&
      typeof window !== "undefined" &&
      window.location.protocol !== "https:"
    ) {
      throw invalidRequest(
        "Administrator authentication requires HTTPS",
      );
    }

    let notifyUnauthorized: (() => void) | undefined;

    if (
      (this.authenticatedManagement || protectedManagement) &&
      !authenticated &&
      !isPublicManagementPath(path)
    ) {
      try {
        notifyUnauthorized =
          this.captureManagementUnauthorized?.();
      } catch {
        // Observer failures must not interfere with
        // management requests.
      }
    }

    const method = policy.method ?? "GET";

    const headers: Record<string, string> = {
      Accept: "application/json",
    };

    if (
      (authenticated || protectedManagement) &&
      method !== "GET"
    ) {
      headers["X-RackOS-CSRF"] = "1";
    }

    if (policy.body !== undefined) {
      headers["Content-Type"] = "application/json";
    }

    const controller = new AbortController();

    const cancelRequest = () =>
      controller.abort("cancelled");

    callerSignal?.addEventListener(
      "abort",
      cancelRequest,
      { once: true },
    );

    const timeout = setTimeout(
      () => controller.abort("timeout"),
      this.timeoutMs,
    );

    try {
      const response = await this.fetcher(path, {
        method,
        headers,

        ...(policy.body !== undefined
          ? { body: policy.body }
          : {}),

        mode: "same-origin",

        credentials: includeCredentials
          ? "same-origin"
          : "omit",

        cache: "no-store",
        redirect: "error",

        signal: controller.signal,
      });

      const contentType = response.headers
        .get("Content-Type")
        ?.split(";")[0]
        ?.trim()
        .toLowerCase();

      const body = await response.text();

      controller.signal.throwIfAborted();

      let data: unknown;

      if (response.status === 204) {
        data = body === "" ? undefined : body;
      } else if (contentType === "application/json") {
        try {
          data = JSON.parse(body);
        } catch {
          // Malformed JSON is handled by
          // response validation.
        }
      }

      if (!acceptedStatuses.includes(response.status)) {
        if (response.status === 401) {
          notifyManagementUnauthorized(
            notifyUnauthorized,
          );
        }

        // Authentication and enrollment errors must
        // not retain arbitrary server details.
        const serverMessage =
          !authenticated &&
          !protectedManagement &&
          isErrorResponse(data)
            ? data.error
            : null;

        const retryAfterSeconds =
          response.status === 429
            ? parseRetryAfter(
                response.headers.get("Retry-After"),
              )
            : null;

        throw new APIError(
          "http",

          authenticated
            ? `Authentication request failed (HTTP ${response.status})`
            : `Management request failed (HTTP ${response.status})`,

          response.status,
          serverMessage,
          retryAfterSeconds,
        );
      }

      if (!validate(data, response.status)) {
        throw new APIError(
          "invalid-response",

          authenticated
            ? "Invalid authentication API response"
            : "Invalid management API response",

          response.status,
        );
      }

      return data;
    } catch (error) {
      if (controller.signal.aborted) {
        if (controller.signal.reason === "timeout") {
          throw new APIError(
            "timeout",

            authenticated
              ? "Authentication request timed out"
              : "Management request timed out",
          );
        }

        throw new APIError(
          "cancelled",
          "Request cancelled",
        );
      }

      if (error instanceof APIError) {
        throw error;
      }

      throw new APIError(
        "network",
        "Unable to communicate with the RackOS appliance",
      );
    } finally {
      clearTimeout(timeout);

      callerSignal?.removeEventListener(
        "abort",
        cancelRequest,
      );
    }
  }

  // Administrator authentication

  login(
    credentials: LoginCredentials,
    options: RequestOptions = {},
  ): Promise<AdministratorSession> {
    return this.request(
      "/api/v1/auth/login",
      isAdministratorSession,
      options,
      [200],
      {
        method: "POST",
        authentication: true,

        body: JSON.stringify({
          username: credentials.username,
          password: credentials.password,
        }),
      },
    );
  }

  async logout(
    options: RequestOptions = {},
  ): Promise<void> {
    await this.request(
      "/api/v1/auth/logout",
      (value): value is undefined =>
        value === undefined,
      options,
      [204],
      {
        method: "POST",
        authentication: true,
      },
    );
  }

  getSession(
    options: RequestOptions = {},
  ): Promise<AdministratorSession> {
    return this.request(
      "/api/v1/auth/session",
      isAdministratorSession,
      options,
      [200],
      {
        authentication: true,
      },
    );
  }

  recordActivity(
    options: RequestOptions = {},
  ): Promise<AdministratorSession> {
    return this.request(
      "/api/v1/auth/activity",
      isAdministratorSession,
      options,
      [200],
      {
        method: "POST",
        authentication: true,
      },
    );
  }

  // Appliance information

  getHealth(
    options: RequestOptions = {},
  ): Promise<ApplianceHealthResponse> {
    return this.request(
      "/healthz",
      isHealthResponse,
      options,
    );
  }

  getReadiness(
    options: RequestOptions = {},
  ): Promise<ApplianceReadinessResponse> {
    return this.request(
      "/readyz",

      (value, status): value is ApplianceReadinessResponse =>
        isReadinessResponse(value) &&
        (
          (status === 200 && value.status === "ready") ||
          (status === 503 && value.status === "not_ready")
        ),

      options,
      [200, 503],
    );
  }

  getVersion(
    options: RequestOptions = {},
  ): Promise<ApplianceVersionResponse> {
    return this.request(
      "/api/v1/version",
      isVersionResponse,
      options,
    );
  }

  // Administrative enrollment

  async getEnrollments(
    query: EnrollmentQuery = {},
    options: RequestOptions = {},
  ): Promise<EnrollmentListResponse> {
    // Preserve the requested filter and cursor while
    // the asynchronous network operation is running.
    const requested = { ...query };

    const queryString =
      buildEnrollmentQuery(requested);

    return this.request(
      "/api/v1/enrollments" + queryString,

      (value): value is EnrollmentListResponse =>
        isEnrollmentPage(value, requested),

      options,
      [200],
      {
        protectedManagement: true,
      },
    );
  }

  async getEnrollment(
    enrollmentID: EnrollmentID,
    options: RequestOptions = {},
  ): Promise<Enrollment> {
    return this.request(
      enrollmentPath(enrollmentID),

      (value): value is Enrollment =>
        isEnrollment(value) &&
        value.id === enrollmentID,

      options,
      [200],
      {
        protectedManagement: true,
      },
    );
  }

  approveEnrollment(
    enrollmentID: EnrollmentID,
    options: RequestOptions = {},
  ): Promise<Enrollment> {
    return this.decideEnrollment(
      enrollmentID,
      "approve",
      options,
    );
  }

  rejectEnrollment(
    enrollmentID: EnrollmentID,
    options: RequestOptions = {},
  ): Promise<Enrollment> {
    return this.decideEnrollment(
      enrollmentID,
      "reject",
      options,
    );
  }

  private async decideEnrollment(
    enrollmentID: EnrollmentID,
    action: "approve" | "reject",
    options: RequestOptions,
  ): Promise<Enrollment> {
    const expectedState =
      action === "approve"
        ? "approved"
        : "rejected";

    return this.request(
      `${enrollmentPath(enrollmentID)}/${action}`,

      (value): value is Enrollment =>
        isEnrollment(value) &&
        value.id === enrollmentID &&
        value.state === expectedState,

      options,
      [200],
      {
        method: "POST",
        protectedManagement: true,
      },
    );
  }


  // Appliance-native monitoring

  listMonitoringChecks(
    options: RequestOptions = {},
  ): Promise<MonitoringListResponse> {
    return this.request(
      MONITORING_CHECKS_PATH,
      isMonitoringListResponse,
      options,
      [200],
      {
        protectedManagement: true,
      },
    );
  }

  async getMonitoringCheck(
    checkID: MonitoringCheckID,
    options: RequestOptions = {},
  ): Promise<MonitoringCheckStatus> {
    return this.request(
      monitoringCheckPath(checkID),

      (value): value is MonitoringCheckStatus =>
        isMonitoringCheckStatus(value) &&
        value.id === checkID,

      options,
      [200],
      {
        protectedManagement: true,
      },
    );
  }

  async getMonitoringHistory(
    checkID: MonitoringCheckID,
    query: MonitoringHistoryQuery = {},
    options: RequestOptions = {},
  ): Promise<MonitoringHistoryResponse> {
    const path =
      monitoringCheckPath(checkID);

    if (!isMonitoringHistoryQuery(query)) {
      throw invalidRequest(
        "Invalid monitoring history query",
      );
    }

    // Preserve the requested pagination parameters
    // throughout the asynchronous request.
    const requested = { ...query };

    const queryString =
      buildMonitoringHistoryQuery(requested);

    return this.request(
      `${path}/history${queryString}`,

      (value): value is MonitoringHistoryResponse =>
        isMonitoringHistoryResponse(
          value,
          checkID,
          requested,
        ),

      options,
      [200],
      {
        protectedManagement: true,
      },
    );
  }


  async createMonitoringCheck(
    config: MonitoringCreateRequest,
    options: RequestOptions = {},
  ): Promise<MonitoringCheckStatus> {
    if (!isMonitoringCheckConfig(config)) {
      throw invalidRequest(
        "Invalid monitoring configuration",
      );
    }

    const requested =
      snapshotMonitoringConfig(config);

    return this.request(
      MONITORING_CHECKS_PATH,

      (value): value is MonitoringCheckStatus =>
        isMonitoringCheckStatus(value) &&
        value.revision === "1" &&
        !value.enabled &&
        value.state === "disabled" &&
        value.latest_result === null &&
        monitoringConfigMatches(
          value,
          requested,
        ),

      options,
      [201],
      {
        method: "POST",
        protectedManagement: true,
        body: JSON.stringify(requested),
      },
    );
  }

  async updateMonitoringCheck(
    checkID: MonitoringCheckID,
    request: MonitoringUpdateRequest,
    options: RequestOptions = {},
  ): Promise<MonitoringCheckStatus> {
    const path =
      monitoringCheckPath(checkID);

    if (!isMonitoringUpdateRequest(request)) {
      throw invalidRequest(
        "Invalid monitoring configuration replacement",
      );
    }

    const config =
      snapshotMonitoringConfig(request);

    const expectedRevision =
      request.expected_revision;

    return this.request(
      path,

      (value): value is MonitoringCheckStatus =>
        isMonitoringCheckStatus(value) &&
        value.id === checkID &&
        validMonitoringMutationRevision(
          value.revision,
          expectedRevision,
        ) &&
        monitoringConfigMatches(value, config) &&
        (
          value.revision === expectedRevision ||
          value.latest_result === null
        ),

      options,
      [200],
      {
        method: "PUT",
        protectedManagement: true,

        body: JSON.stringify({
          ...config,
          expected_revision: expectedRevision,
        }),
      },
    );
  }

  enableMonitoringCheck(
    checkID: MonitoringCheckID,
    expectedRevision: MonitoringRevision,
    options: RequestOptions = {},
  ): Promise<MonitoringCheckStatus> {
    return this.setMonitoringCheckEnabled(
      checkID,
      expectedRevision,
      true,
      options,
    );
  }

  disableMonitoringCheck(
    checkID: MonitoringCheckID,
    expectedRevision: MonitoringRevision,
    options: RequestOptions = {},
  ): Promise<MonitoringCheckStatus> {
    return this.setMonitoringCheckEnabled(
      checkID,
      expectedRevision,
      false,
      options,
    );
  }

  private async setMonitoringCheckEnabled(
    checkID: MonitoringCheckID,
    expectedRevision: MonitoringRevision,
    enabled: boolean,
    options: RequestOptions,
  ): Promise<MonitoringCheckStatus> {
    const path =
      monitoringCheckPath(checkID);

    validateMonitoringRevision(
      expectedRevision,
    );

    const action =
      enabled ? "enable" : "disable";

    return this.request(
      `${path}/${action}`,

      (value): value is MonitoringCheckStatus =>
        isMonitoringCheckStatus(value) &&
        value.id === checkID &&
        value.enabled === enabled &&
        validMonitoringMutationRevision(
          value.revision,
          expectedRevision,
        ) &&
        (
          value.revision === expectedRevision ||
          value.latest_result === null
        ),

      options,
      [200],
      {
        method: "POST",
        protectedManagement: true,

        body: JSON.stringify({
          expected_revision: expectedRevision,
        }),
      },
    );
  }

  async deleteMonitoringCheck(
    checkID: MonitoringCheckID,
    expectedRevision: MonitoringRevision,
    options: RequestOptions = {},
  ): Promise<void> {
    const path =
      monitoringCheckPath(checkID);

    validateMonitoringRevision(
      expectedRevision,
    );

    const parameters = new URLSearchParams();

    parameters.set(
      "expected_revision",
      expectedRevision,
    );

    await this.request(
      `${path}?${parameters.toString()}`,

      (value): value is undefined =>
        value === undefined,

      options,
      [204],
      {
        method: "DELETE",
        protectedManagement: true,
      },
    );
  }

    // Appliance-native connectors

  listConnectors(
    options: RequestOptions = {},
  ): Promise<ConnectorListResponse> {
    return this.request(
      CONNECTORS_PATH,
      isConnectorListResponse,
      options,
      [200],
      { protectedManagement: true },
    );
  }

  async getConnector(
    id: ConnectorID,
    options: RequestOptions = {},
  ): Promise<ConnectorObservation> {
    return this.request(
      connectorPath(id),

      (value): value is ConnectorObservation =>
        isConnectorObservation(value) &&
        value.id === id,

      options,
      [200],
      { protectedManagement: true },
    );
  }

  async getConnectorHistory(
    id: ConnectorID,
    options: RequestOptions = {},
  ): Promise<ConnectorHistoryResponse> {
    return this.request(
      `${connectorPath(id)}/history`,

      (value): value is ConnectorHistoryResponse =>
        isConnectorHistoryResponse(value, id),

      options,
      [200],
      { protectedManagement: true },
    );
  }

  async createConnector(
    request: ConnectorCreateRequest,
    options: RequestOptions = {},
  ): Promise<ConnectorConfiguration> {
    if (!isConnectorConfig(request)) {
      throw invalidRequest(
        "Invalid connector configuration",
      );
    }

    const config = snapshotConnectorConfig(request);

    return this.request(
      CONNECTORS_PATH,

      (value): value is ConnectorConfiguration =>
        isConnectorConfiguration(value) &&
        value.revision === "1" &&
        value.credential_generation === "0" &&
        !value.credentials_provisioned &&
        !value.enabled &&
        connectorConfigMatches(value, config),

      options,
      [201],
      {
        method: "POST",
        protectedManagement: true,
        body: JSON.stringify(config),
      },
    );
  }

  async updateConnector(
    id: ConnectorID,
    request: ConnectorUpdateRequest,
    options: RequestOptions = {},
  ): Promise<ConnectorConfiguration> {
    const path = connectorPath(id);

    if (!isConnectorUpdateRequest(request)) {
      throw invalidRequest(
        "Invalid connector configuration replacement",
      );
    }

    const config = snapshotConnectorConfig(request);
    const revision = request.expected_revision;

    return this.request(
      path,

      (value): value is ConnectorConfiguration =>
        isConnectorConfiguration(value) &&
        value.id === id &&
        validConnectorMutationRevision(
          value.revision,
          revision,
        ) &&
        connectorConfigMatches(value, config),

      options,
      [200],
      {
        method: "PUT",
        protectedManagement: true,

        body: JSON.stringify({
          ...config,
          expected_revision: revision,
        }),
      },
    );
  }

  enableConnector(
    id: ConnectorID,
    revision: ConnectorRevision,
    options: RequestOptions = {},
  ): Promise<ConnectorConfiguration> {
    return this.setConnectorEnabled(
      id,
      revision,
      true,
      options,
    );
  }

  disableConnector(
    id: ConnectorID,
    revision: ConnectorRevision,
    options: RequestOptions = {},
  ): Promise<ConnectorConfiguration> {
    return this.setConnectorEnabled(
      id,
      revision,
      false,
      options,
    );
  }

  private async setConnectorEnabled(
    id: ConnectorID,
    revision: ConnectorRevision,
    enabled: boolean,
    options: RequestOptions,
  ): Promise<ConnectorConfiguration> {
    const path = connectorPath(id);

    validateConnectorRevision(revision);

    return this.request(
      `${path}/${enabled ? "enable" : "disable"}`,

      (value): value is ConnectorConfiguration =>
        isConnectorConfiguration(value) &&
        value.id === id &&
        value.enabled === enabled &&
        validConnectorMutationRevision(
          value.revision,
          revision,
        ),

      options,
      [200],
      {
        method: "POST",
        protectedManagement: true,

        body: JSON.stringify({
          expected_revision: revision,
        }),
      },
    );
  }

  async replaceConnectorCredentials(
    id: ConnectorID,
    request: ConnectorCredentialRequest,
    options: RequestOptions = {},
  ): Promise<ConnectorConfiguration> {
    const path = connectorPath(id);

    if (!isConnectorCredentialRequest(request)) {
      throw invalidRequest(
        "Invalid connector credential replacement",
      );
    }

    const config = snapshotConnectorConfig(request);
    const revision = request.expected_revision;

    return this.request(
      `${path}/credentials`,

      (value): value is ConnectorConfiguration =>
        isConnectorConfiguration(value) &&
        value.id === id &&
        BigInt(value.revision) === BigInt(revision) + 1n &&
        value.credentials_provisioned &&
        !value.enabled &&
        connectorConfigMatches(value, config),

      options,
      [200],
      {
        method: "PUT",
        protectedManagement: true,

        body: JSON.stringify({
          ...config,
          expected_revision: revision,

          token_id: request.token_id,
          token_secret: request.token_secret,

          trust_mode: request.trust_mode,
          ca_bundle: request.ca_bundle,
        }),
      },
    );
  }

  async removeConnectorCredentials(
    id: ConnectorID,
    revision: ConnectorRevision,
    options: RequestOptions = {},
  ): Promise<ConnectorConfiguration> {
    const path = connectorPath(id);

    validateConnectorRevision(revision);

    return this.request(
      `${path}/credentials?expected_revision=${revision}`,

      (value): value is ConnectorConfiguration =>
        isConnectorConfiguration(value) &&
        value.id === id &&
        !value.credentials_provisioned &&
        !value.enabled &&
        validConnectorMutationRevision(
          value.revision,
          revision,
        ),

      options,
      [200],
      {
        method: "DELETE",
        protectedManagement: true,
      },
    );
  }

  async deleteConnector(
    id: ConnectorID,
    revision: ConnectorRevision,
    options: RequestOptions = {},
  ): Promise<void> {
    const path = connectorPath(id);

    validateConnectorRevision(revision);

    await this.request(
      `${path}?expected_revision=${revision}`,

      (value): value is undefined =>
        value === undefined,

      options,
      [204],
      {
        method: "DELETE",
        protectedManagement: true,
      },
    );
  }

  // Registered devices

  getDevices(
    options: RequestOptions = {},
  ): Promise<DeviceListResponse> {
    return this.request(
      "/api/v1/devices",
      isDeviceList,
      options,
    );
  }

  getDeviceSummary(
    options: RequestOptions = {},
  ): Promise<DeviceSummaryResponse> {
    return this.request(
      "/api/v1/devices/summary",
      isDeviceSummary,
      options,
    );
  }

  async getDevice(
    deviceID: DeviceID,
    options: RequestOptions = {},
  ): Promise<Device> {
    return this.request(
      devicePath(deviceID),

      (value): value is Device =>
        isDevice(value) &&
        value.id === deviceID,

      options,
    );
  }

  // Hardware inventory

  async getInventory(
    deviceID: DeviceID,
    options: RequestOptions = {},
  ): Promise<HardwareInventory | null> {
    try {
      return await this.request(
        `${devicePath(deviceID)}/inventory`,

        (value): value is HardwareInventory =>
          isHardwareInventory(value) &&
          value.device_id === deviceID,

        options,
      );
    } catch (error) {
      if (
        isMissingMeasurement(
          error,
          "no inventory snapshot found",
        )
      ) {
        return null;
      }

      throw error;
    }
  }

  // Latest performance

  async getLatestPerformance(
    deviceID: DeviceID,
    options: RequestOptions = {},
  ): Promise<PerformanceRecord | null> {
    try {
      return await this.request(
        `${devicePath(deviceID)}/performance/latest`,

        (value): value is PerformanceRecord =>
          isPerformanceRecord(value) &&
          value.device_id === deviceID,

        options,
      );
    } catch (error) {
      if (
        isMissingMeasurement(
          error,
          "no performance samples found",
        )
      ) {
        return null;
      }

      throw error;
    }
  }

  // Single historical page

  async getPerformanceHistory(
    deviceID: DeviceID,
    query: PerformanceHistoryQuery = {},
    options: RequestOptions = {},
  ): Promise<PerformanceHistoryResponse> {
    const path =
      `${devicePath(deviceID)}/performance/history`;

    const queryString = buildHistoryQuery(query);

    const limit =
      query.limit ?? DEFAULT_HISTORY_LIMIT;

    return this.request(
      path + queryString,

      (value): value is PerformanceHistoryResponse =>
        isPerformanceHistory(value) &&
        value.device_id === deviceID &&
        value.count <= limit,

      options,
    );
  }

  /**
   * Retrieve a bounded number of historical pages.
   *
   * Preserve API ordering and deduplicate samples
   * without converting timestamps or counters.
   */
  async getPerformanceHistoryRange(
    deviceID: DeviceID,
    query: Omit<PerformanceHistoryQuery, "cursor"> = {},
    options: HistoryRangeOptions = {},
  ): Promise<PerformanceHistoryRange> {
    validateDeviceID(deviceID);

    const maxPages =
      options.maxPages ?? DEFAULT_HISTORY_PAGES;

    if (
      !Number.isInteger(maxPages) ||
      maxPages < 1 ||
      maxPages > MAX_HISTORY_PAGES
    ) {
      throw invalidRequest(
        "History page budget must be between 1 and 10",
      );
    }

    const baseQuery: PerformanceHistoryQuery = {
      limit: query.limit ?? MAX_HISTORY_LIMIT,
    };

    if (query.from !== undefined) {
      baseQuery.from = query.from;
    }

    if (query.to !== undefined) {
      baseQuery.to = query.to;
    }

    const samples: PerformanceRecord[] = [];

    const seenSamples = new Set<string>();
    const seenCursors = new Set<string>();

    let pagesFetched = 0;

    let nextCursor: HistoryCursor | null = null;

    for (
      let pageNumber = 0;
      pageNumber < maxPages;
      pageNumber++
    ) {
      const pageQuery: PerformanceHistoryQuery = {
        ...baseQuery,
      };

      if (nextCursor !== null) {
        pageQuery.cursor = nextCursor;
      }

      const page =
        await this.getPerformanceHistory(
          deviceID,
          pageQuery,
          options,
        );

      pagesFetched++;

      for (const sample of page.samples) {
        if (!seenSamples.has(sample.sample_id)) {
          seenSamples.add(sample.sample_id);
          samples.push(sample);
        }
      }

      nextCursor = page.next_cursor;

      if (nextCursor === null) {
        break;
      }

      if (seenCursors.has(nextCursor)) {
        throw new APIError(
          "invalid-response",
          "Repeated historical continuation cursor",
        );
      }

      seenCursors.add(nextCursor);
    }

    return {
      samples,
      pagesFetched,
      hasMore: nextCursor !== null,
      nextCursor,
    };
  }
}
