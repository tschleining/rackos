
import {
  describe,
  expect,
  it,
} from "vitest";

import type {
  MonitoringCheckConfig,
  MonitoringCheckStatus,
  MonitoringResult,
} from "../src/monitoring";

import {
  isMonitoringAddress,
  isMonitoringCheckConfig,
  isMonitoringCheckID,
  isMonitoringCheckStatus,
  isMonitoringHistoryCursor,
  isMonitoringHistoryQuery,
  isMonitoringHistoryResponse,
  isMonitoringListResponse,
  isMonitoringResult,
  isMonitoringRevision,
  isMonitoringSequence,
  MAX_MONITORING_CHECKS,
} from "../src/monitoring-validation";

const checkID =
  "e2a104d8-9c72-4b31-8fa2-63001b24c9e8";

const otherCheckID =
  "00000000-0000-4000-8000-000000000001";

const resultID =
  "684f5a92-10a8-4cf2-b60e-0c5664ad8a12";

const otherResultID =
  "00000000-0000-4000-8000-000000000002";

const config: MonitoringCheckConfig = {
  name: "NAS HTTPS",
  type: "https",

  address: "192.168.1.10",
  port: 443,

  path: "/health",
  server_name: "nas.home.arpa",

  interval_seconds: 60,
  timeout_seconds: 5,
};

const result: MonitoringResult = {
  id: resultID,
  check_id: checkID,

  revision: "3",
  sequence: "9007199254740993",

  started_at: "2026-11-30T12:05:01Z",
  completed_at: "2026-11-30T12:05:01.024Z",

  duration_millis: 24,

  classification: "success",
  http_status: 200,
};

const status: MonitoringCheckStatus = {
  ...config,

  id: checkID,
  revision: "3",

  enabled: true,

  created_at: "2026-11-30T12:00:00Z",
  updated_at: "2026-11-30T12:05:00Z",

  state: "healthy",
  latest_result: result,
};

describe("monitoring identity validation", () => {
  it("accepts canonical UUID version 4 identities", () => {
    expect(
      isMonitoringCheckID(checkID),
    ).toBe(true);
  });

  it.each([
    "",
    checkID.toUpperCase(),
    `${checkID}\n`,
    `${checkID}/enable`,
    checkID.replace("-4b31-", "-5b31-"),
    checkID.replace("-8fa2-", "-7fa2-"),
  ])("rejects invalid identity %j", (value) => {
    expect(
      isMonitoringCheckID(value),
    ).toBe(false);
  });
});

describe("monitoring integer precision", () => {
  it.each([
    "1",
    "9007199254740993",
    "9223372036854775807",
  ])("accepts positive int64 %s", (value) => {
    expect(
      isMonitoringRevision(value),
    ).toBe(true);

    expect(
      isMonitoringSequence(value),
    ).toBe(true);
  });

  it.each([
    "",
    "0",
    "01",
    "-1",
    "+1",
    "1.0",
    "1e3",
    " 1",
    "1\n",
    "9223372036854775808",
    1,
    null,
  ])("rejects noncanonical integer %j", (value) => {
    expect(
      isMonitoringRevision(value),
    ).toBe(false);

    expect(
      isMonitoringSequence(value),
    ).toBe(false);
  });
});

describe("monitoring configuration validation", () => {
  it.each([
    "10.0.0.1",
    "172.16.0.1",
    "172.31.255.254",
    "192.168.1.10",
  ])("accepts private IPv4 syntax %s", (value) => {
    expect(
      isMonitoringAddress(value),
    ).toBe(true);
  });

  it.each([
    "127.0.0.1",
    "8.8.8.8",
    "169.254.1.1",
    "172.15.0.1",
    "172.32.0.1",
    "192.168.001.10",
    "192.168.1.256",
    "192.168.1.10\n",
    "192.168.1",
    "0.0.0.0",
    "::1",
    "nas.home.arpa",
  ])("rejects invalid address %s", (value) => {
    expect(
      isMonitoringAddress(value),
    ).toBe(false);
  });

  it("accepts supported protocol configurations", () => {
    expect(
      isMonitoringCheckConfig(config),
    ).toBe(true);

    expect(
      isMonitoringCheckConfig({
        ...config,
        type: "tcp",
        path: "",
        server_name: "",
      }),
    ).toBe(true);

    expect(
      isMonitoringCheckConfig({
        ...config,
        type: "http",
        port: 80,
        server_name: "",
      }),
    ).toBe(true);

    expect(
      isMonitoringCheckConfig({
        ...config,
        server_name: "",
      }),
    ).toBe(true);
  });

  const invalidConfigurations: unknown[] = [
    { ...config, name: "" },
    { ...config, name: " NAS" },
    { ...config, name: "NAS\u202E" },
    { ...config, name: "NAS\uD800" },
    { ...config, name: "é".repeat(65) },

    { ...config, type: "icmp" },

    { ...config, port: 0 },
    { ...config, port: 65536 },
    { ...config, port: 443.5 },

    { ...config, interval_seconds: 29 },
    { ...config, interval_seconds: 86401 },
    { ...config, timeout_seconds: 0 },
    { ...config, timeout_seconds: 11 },

    { ...config, type: "tcp" },
    { ...config, type: "http" },

    { ...config, path: "" },
    { ...config, path: "health" },
    { ...config, path: "//health" },
    { ...config, path: "/a/../health" },
    { ...config, path: "/./health" },
    { ...config, path: "/%68ealth" },
    { ...config, path: "/health?x=1" },
    { ...config, path: "/health#fragment" },

    { ...config, server_name: "NAS.home.arpa" },
    { ...config, server_name: "192.168.1.10" },
    { ...config, server_name: "-nas.home.arpa" },
    { ...config, server_name: "nas..home.arpa" },
    { ...config, server_name: "nas.home.arpa." },
    { ...config, server_name: "123" },

    { ...config, enabled: true },
    { ...config, expected_revision: "1" },
    { ...config, path: undefined },
    { ...config, server_name: null },
  ];

  it.each(invalidConfigurations)(
    "rejects invalid configuration %#",
    (value) => {
      expect(
        isMonitoringCheckConfig(value),
      ).toBe(false);
    },
  );
});

describe("monitoring execution result validation", () => {
  it("preserves exact sequence strings", () => {
    expect(
      isMonitoringResult(result),
    ).toBe(true);

    expect(result.sequence).toBe(
      "9007199254740993",
    );
  });

  it("does not derive duration from timestamps", () => {
    expect(
      isMonitoringResult({
        ...result,
        duration_millis: 30,
      }),
    ).toBe(true);
  });

  it.each([
    "connection_refused",
    "timeout",
    "network_failure",
    "tls_verification_failure",
    "policy_denied",
    "internal_failure",
  ])("accepts classified result %s", (classification) => {
    expect(
      isMonitoringResult({
        ...result,
        classification,
        http_status: null,
      }),
    ).toBe(true);
  });

  it("accepts an HTTP response failure", () => {
    expect(
      isMonitoringResult({
        ...result,
        classification: "http_status_failure",
        http_status: 503,
      }),
    ).toBe(true);
  });

  const invalidResults: unknown[] = [
    { ...result, sequence: 42 },
    { ...result, revision: "0" },

    { ...result, duration_millis: -1 },
    { ...result, duration_millis: 0.5 },
    {
      ...result,
      duration_millis: 9_223_372_036_855,
    },

    {
      ...result,
      completed_at: "2026-11-30T12:05:00Z",
    },
    {
      ...result,
      started_at: "2026-02-30T12:05:00Z",
    },
    {
      ...result,
      started_at: "2026-11-30T12:05:01.0001Z",
    },

    { ...result, http_status: 0 },
    { ...result, http_status: 404 },
    { ...result, http_status: undefined },

    {
      ...result,
      classification: "timeout",
      http_status: 200,
    },
    {
      ...result,
      classification: "http_status_failure",
      http_status: 200,
    },
    {
      ...result,
      classification: "http_status_failure",
      http_status: null,
    },
    {
      ...result,
      classification: "unexpected",
    },

    {
      ...result,
      diagnostic: "private internal information",
    },
  ];

  it.each(invalidResults)(
    "rejects invalid result %#",
    (value) => {
      expect(
        isMonitoringResult(value),
      ).toBe(false);
    },
  );
});

describe("monitoring status validation", () => {
  it("accepts authoritative healthy status", () => {
    expect(
      isMonitoringCheckStatus(status),
    ).toBe(true);
  });

  it("accepts unknown health with a prior successful result", () => {
    expect(
      isMonitoringCheckStatus({
        ...status,
        state: "unknown",
      }),
    ).toBe(true);
  });

  it("accepts unknown health without a result", () => {
    expect(
      isMonitoringCheckStatus({
        ...status,
        state: "unknown",
        latest_result: null,
      }),
    ).toBe(true);
  });

  it("accepts a disabled check", () => {
    expect(
      isMonitoringCheckStatus({
        ...status,
        enabled: false,
        state: "disabled",
        latest_result: null,
      }),
    ).toBe(true);
  });

  it("accepts policy denial as unknown health", () => {
    expect(
      isMonitoringCheckStatus({
        ...status,
        state: "unknown",

        latest_result: {
          ...result,
          classification: "policy_denied",
          http_status: null,
        },
      }),
    ).toBe(true);
  });

  const invalidStatuses: unknown[] = [
    { ...status, enabled: false },
    { ...status, state: "disabled" },
    { ...status, latest_result: null },
    { ...status, latest_result: undefined },

    {
      ...status,
      latest_result: {
        ...result,
        check_id: otherCheckID,
      },
    },
    {
      ...status,
      latest_result: {
        ...result,
        revision: "2",
      },
    },
    {
      ...status,
      latest_result: {
        ...result,
        revision: "4",
      },
    },

    {
      ...status,
      updated_at: "2026-11-30T12:06:00Z",
    },
    {
      ...status,
      updated_at: "2026-11-30T11:59:00Z",
    },

    {
      ...status,
      type: "tcp",
      path: "",
      server_name: "",
    },

    {
      ...status,
      state: "unhealthy",
    },
    {
      ...status,
      latest_result: {
        ...result,
        classification: "timeout",
        http_status: null,
      },
    },

    {
      ...status,
      token_hash: "private",
    },
  ];

  it.each(invalidStatuses)(
    "rejects inconsistent status %#",
    (value) => {
      expect(
        isMonitoringCheckStatus(value),
      ).toBe(false);
    },
  );
});

describe("monitoring collection validation", () => {
  it("accepts an empty collection", () => {
    expect(
      isMonitoringListResponse({
        checks: [],
        total: 0,
      }),
    ).toBe(true);
  });

  it("accepts a bounded collection", () => {
    expect(
      isMonitoringListResponse({
        checks: [status],
        total: 1,
      }),
    ).toBe(true);
  });

  it("enforces deterministic ordering", () => {
    const earlier: MonitoringCheckStatus = {
      ...status,
      id: otherCheckID,
      state: "unknown",
      latest_result: null,
    };

    expect(
      isMonitoringListResponse({
        checks: [earlier, status],
        total: 2,
      }),
    ).toBe(true);

    expect(
      isMonitoringListResponse({
        checks: [status, earlier],
        total: 2,
      }),
    ).toBe(false);
  });

  it("rejects duplicate identities", () => {
    expect(
      isMonitoringListResponse({
        checks: [status, status],
        total: 2,
      }),
    ).toBe(false);
  });

  it("rejects inconsistent collection sizes", () => {
    expect(
      isMonitoringListResponse({
        checks: [status],
        total: 2,
      }),
    ).toBe(false);

    expect(
      isMonitoringListResponse({
        checks: null,
        total: 0,
      }),
    ).toBe(false);

    expect(
      isMonitoringListResponse({
        checks: Array.from(
          { length: MAX_MONITORING_CHECKS + 1 },
          () => status,
        ),
        total: MAX_MONITORING_CHECKS + 1,
      }),
    ).toBe(false);
  });
});

describe("monitoring history validation", () => {
  // Synthetic server cursor fixtures. Production
  // clients must use server-supplied cursors.
  const cursor = "YWJj";
  const previousCursor = "ZGVm";

  const older: MonitoringResult = {
    ...result,
    id: otherResultID,
    revision: "2",
    sequence: "9007199254740992",
  };

  it("accepts an empty final page", () => {
    expect(
      isMonitoringHistoryResponse(
        {
          results: [],
          next_cursor: null,
        },
        checkID,
      ),
    ).toBe(true);
  });

  it("accepts history from earlier revisions", () => {
    expect(
      isMonitoringHistoryResponse(
        {
          results: [result, older],
          next_cursor: null,
        },
        checkID,
      ),
    ).toBe(true);
  });

  it("preserves sequence ordering above MAX_SAFE_INTEGER", () => {
    expect(
      isMonitoringHistoryResponse(
        {
          results: [older, result],
          next_cursor: null,
        },
        checkID,
      ),
    ).toBe(false);
  });

  it("accepts a full continuation page", () => {
    expect(
      isMonitoringHistoryResponse(
        {
          results: [result],
          next_cursor: cursor,
        },
        checkID,
        {
          limit: 1,
          cursor: previousCursor,
        },
      ),
    ).toBe(true);
  });

  it("rejects partial continuation pages", () => {
    expect(
      isMonitoringHistoryResponse(
        {
          results: [result],
          next_cursor: cursor,
        },
        checkID,
        { limit: 2 },
      ),
    ).toBe(false);
  });

  it("rejects repeated continuation cursors", () => {
    expect(
      isMonitoringHistoryResponse(
        {
          results: [result],
          next_cursor: cursor,
        },
        checkID,
        {
          limit: 1,
          cursor,
        },
      ),
    ).toBe(false);
  });

  it("rejects results from another check", () => {
    expect(
      isMonitoringHistoryResponse(
        {
          results: [{
            ...result,
            check_id: otherCheckID,
          }],
          next_cursor: null,
        },
        checkID,
      ),
    ).toBe(false);
  });

  it("rejects duplicate result identities", () => {
    expect(
      isMonitoringHistoryResponse(
        {
          results: [
            result,
            {
              ...older,
              id: result.id,
            },
          ],
          next_cursor: null,
        },
        checkID,
      ),
    ).toBe(false);
  });

  it("rejects oversized pages", () => {
    expect(
      isMonitoringHistoryResponse(
        {
          results: [result, older],
          next_cursor: null,
        },
        checkID,
        { limit: 1 },
      ),
    ).toBe(false);
  });

  it.each([
    "",
    "a",
    "YWJj=",
    "YWJj\n",
    "YWJj+",
    "YWJj/",
    "a".repeat(513),
  ])("rejects invalid cursor syntax %j", (value) => {
    expect(
      isMonitoringHistoryCursor(value),
    ).toBe(false);
  });

  it.each([
    { limit: 0 },
    { limit: 101 },
    { limit: 1.5 },
    { limit: "50" },
    { cursor: "" },
    { cursor: "YWJj=" },
    { unexpected: true },
  ])("rejects invalid history query %#", (value) => {
    expect(
      isMonitoringHistoryQuery(value),
    ).toBe(false);
  });
});
