
import {
  afterEach,
  describe,
  expect,
  it,
  vi,
} from "vitest";

import {
  RackOSAPIClient,
  type MonitoringCheckStatus,
  type MonitoringHistoryQuery,
  type MonitoringHistoryResponse,
  type MonitoringListResponse,
  type MonitoringResult,
  type MonitoringCheckConfig,
  type MonitoringUpdateRequest,
} from "@rackos/api-client";

const checkID =
  "e2a104d8-9c72-4b31-8fa2-63001b24c9e8";

const otherCheckID =
  "00000000-0000-4000-8000-000000000001";

const resultID =
  "684f5a92-10a8-4cf2-b60e-0c5664ad8a12";

const otherResultID =
  "00000000-0000-4000-8000-000000000002";

const collectionPath =
  "/api/v1/monitoring/checks";

const detailPath =
  `${collectionPath}/${checkID}`;

const historyPath =
  `${detailPath}/history`;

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

const olderResult: MonitoringResult = {
  ...result,

  id: otherResultID,
  revision: "2",
  sequence: "9007199254740992",

  started_at: "2026-11-30T12:02:00Z",
  completed_at: "2026-11-30T12:02:00.024Z",
};

const check: MonitoringCheckStatus = {
  id: checkID,
  revision: "3",

  name: "NAS HTTPS",
  type: "https",

  address: "192.168.1.10",
  port: 443,

  path: "/health",
  server_name: "nas.home.arpa",

  interval_seconds: 60,
  timeout_seconds: 5,

  enabled: true,

  created_at: "2026-11-30T12:00:00Z",
  updated_at: "2026-11-30T12:05:00Z",

  state: "healthy",
  latest_result: result,
};

const disabledCheck: MonitoringCheckStatus = {
  ...check,

  id: otherCheckID,
  revision: "1",

  enabled: false,
  state: "disabled",
  latest_result: null,
};

const collection: MonitoringListResponse = {
  checks: [disabledCheck, check],
  total: 2,
};

const history: MonitoringHistoryResponse = {
  results: [result, olderResult],
  next_cursor: null,
};

// Synthetic opaque server cursor.
// The client must not construct production cursors.
const cursor = "YWJj";

function jsonResponse(
  body: unknown,
  status = 200,
): Response {
  return new Response(
    JSON.stringify(body),
    {
      status,
      headers: {
        "Content-Type":
          "application/json; charset=utf-8",
      },
    },
  );
}

function createTestClient(
  timeoutMs = 10000,
) {
  const fetcher = vi.fn<typeof fetch>();

  const unauthorized = vi.fn();

  const captureUnauthorized = vi.fn(
    () => unauthorized,
  );

  const api = new RackOSAPIClient({
    fetch: fetcher,
    timeoutMs,

    // Monitoring operations independently require
    // authenticated management access.
    authenticatedManagement: false,

    captureManagementUnauthorized:
      captureUnauthorized,
  });

  return {
    api,
    fetcher,
    unauthorized,
    captureUnauthorized,
  };
}

function pendingFetch(
  _input: RequestInfo | URL,
  init?: RequestInit,
): Promise<Response> {
  return new Promise(
    (_resolve, reject) => {
      const signal = init?.signal;

      if (!signal) {
        reject(
          new Error("Missing abort signal"),
        );

        return;
      }

      if (signal.aborted) {
        reject(signal.reason);
        return;
      }

      signal.addEventListener(
        "abort",
        () => reject(signal.reason),
        { once: true },
      );
    },
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("Monitoring collection retrieval", () => {
  it("retrieves checks through authenticated management", async () => {
    const {
      api,
      fetcher,
      captureUnauthorized,
    } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(collection),
    );

    await expect(
      api.listMonitoringChecks(),
    ).resolves.toEqual(collection);

    expect(fetcher).toHaveBeenCalledOnce();

    expect(fetcher).toHaveBeenCalledWith(
      collectionPath,
      expect.objectContaining({
        method: "GET",
        credentials: "same-origin",
        mode: "same-origin",
        cache: "no-store",
        redirect: "error",

        headers: {
          Accept: "application/json",
        },

        signal: expect.any(AbortSignal),
      }),
    );

    expect(
      fetcher.mock.calls[0]?.[1]?.body,
    ).toBeUndefined();

    expect(
      captureUnauthorized,
    ).toHaveBeenCalledOnce();
  });

  it("accepts an empty collection", async () => {
    const { api, fetcher } =
      createTestClient();

    const empty: MonitoringListResponse = {
      checks: [],
      total: 0,
    };

    fetcher.mockResolvedValue(
      jsonResponse(empty),
    );

    await expect(
      api.listMonitoringChecks(),
    ).resolves.toEqual(empty);
  });

  it.each([
    { checks: null, total: 0 },
    { checks: [], total: 1 },
    { checks: [check, check], total: 2 },
    { checks: [check, disabledCheck], total: 2 },

    {
      checks: [check],
      total: 1,
      unexpected: "private information",
    },

    {
      checks: [{
        ...check,
        diagnostic: "private information",
      }],
      total: 1,
    },
  ])("rejects invalid collections %#", async (payload) => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(payload),
    );

    await expect(
      api.listMonitoringChecks(),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });
});

describe("Individual monitoring check retrieval", () => {
  it("retrieves the requested check", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(check),
    );

    await expect(
      api.getMonitoringCheck(checkID),
    ).resolves.toEqual(check);

    expect(fetcher).toHaveBeenCalledWith(
      detailPath,
      expect.objectContaining({
        method: "GET",
        credentials: "same-origin",
        redirect: "error",
        cache: "no-store",
      }),
    );
  });

  it("preserves precise revision and sequence strings", async () => {
    const { api, fetcher } =
      createTestClient();

    const preciseCheck = {
      ...check,

      revision: "9223372036854775807",

      latest_result: {
        ...result,
        revision: "9223372036854775807",
      },
    };

    fetcher.mockResolvedValue(
      jsonResponse(preciseCheck),
    );

    const response =
      await api.getMonitoringCheck(checkID);

    expect(response.revision).toBe(
      "9223372036854775807",
    );

    expect(
      response.latest_result?.sequence,
    ).toBe("9007199254740993");
  });

  it("rejects a response for a different check", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(disabledCheck),
    );

    await expect(
      api.getMonitoringCheck(checkID),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects results from obsolete revisions", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({
        ...check,
        latest_result: olderResult,
      }),
    );

    await expect(
      api.getMonitoringCheck(checkID),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it.each([
    "",
    "invalid",
    "../devices",
    checkID.toUpperCase(),
    `${checkID}/enable`,
    `${checkID}?limit=100`,
    `${checkID}\n`,
    `%65${checkID.slice(1)}`,
  ])("rejects invalid check IDs %j", async (id) => {
    const { api, fetcher } =
      createTestClient();

    await expect(
      api.getMonitoringCheck(id),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    await expect(
      api.getMonitoringHistory(id),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it("preserves missing-check errors", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(
        {
          error: "monitoring check not found",
        },
        404,
      ),
    );

    await expect(
      api.getMonitoringCheck(checkID),
    ).rejects.toMatchObject({
      kind: "http",
      status: 404,
      serverMessage: null,
    });
  });
});

describe("Monitoring history retrieval", () => {
  it("retrieves history without unnecessary query parameters", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(history),
    );

    await expect(
      api.getMonitoringHistory(checkID),
    ).resolves.toEqual(history);

    expect(fetcher).toHaveBeenCalledWith(
      historyPath,
      expect.objectContaining({
        method: "GET",
        credentials: "same-origin",
        mode: "same-origin",
        cache: "no-store",
        redirect: "error",

        headers: {
          Accept: "application/json",
        },
      }),
    );
  });

  it("passes opaque pagination cursors unchanged", async () => {
    const { api, fetcher } =
      createTestClient();

    const firstPage: MonitoringHistoryResponse = {
      results: [result],
      next_cursor: cursor,
    };

    const secondPage: MonitoringHistoryResponse = {
      results: [olderResult],
      next_cursor: null,
    };

    fetcher
      .mockResolvedValueOnce(
        jsonResponse(firstPage),
      )
      .mockResolvedValueOnce(
        jsonResponse(secondPage),
      );

    const first =
      await api.getMonitoringHistory(
        checkID,
        { limit: 1 },
      );

    expect(first).toEqual(firstPage);
    expect(first.next_cursor).toBe(cursor);

    const second =
      await api.getMonitoringHistory(
        checkID,
        {
          limit: 1,
          cursor: first.next_cursor!,
        },
      );

    expect(second).toEqual(secondPage);

    expect(fetcher).toHaveBeenNthCalledWith(
      1,
      `${historyPath}?limit=1`,
      expect.any(Object),
    );

    expect(fetcher).toHaveBeenNthCalledWith(
      2,
      `${historyPath}?limit=1&cursor=${cursor}`,
      expect.any(Object),
    );
  });

  it("accepts an empty final history page", async () => {
    const { api, fetcher } =
      createTestClient();

    const empty: MonitoringHistoryResponse = {
      results: [],
      next_cursor: null,
    };

    fetcher.mockResolvedValue(
      jsonResponse(empty),
    );

    await expect(
      api.getMonitoringHistory(
        checkID,
        { cursor },
      ),
    ).resolves.toEqual(empty);
  });

  it("preserves the original query during the request", async () => {
    const { api, fetcher } =
      createTestClient();

    const query: MonitoringHistoryQuery = {
      limit: 2,
    };

    fetcher.mockImplementation(
      async () => {
        // Simulate the caller changing its query
        // while the original request is active.
        query.limit = 1;

        return jsonResponse(history);
      },
    );

    await expect(
      api.getMonitoringHistory(
        checkID,
        query,
      ),
    ).resolves.toEqual(history);

    expect(fetcher).toHaveBeenCalledWith(
      `${historyPath}?limit=2`,
      expect.any(Object),
    );
  });

  it.each([
    { limit: 0 },
    { limit: -1 },
    { limit: 101 },
    { limit: 1.5 },
    { limit: Number.NaN },
    { limit: Number.POSITIVE_INFINITY },
    { limit: "50" },
    { cursor: "" },
    { cursor: "YWJj=" },
    { cursor: "YWJj\n" },
    { cursor: `${cursor}&limit=100` },
    { cursor: "a".repeat(513) },
    { unknown: true },
    null,
  ])("rejects invalid history queries %#", async (query) => {
    const { api, fetcher } =
      createTestClient();

    await expect(
      api.getMonitoringHistory(
        checkID,
        query as MonitoringHistoryQuery,
      ),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it.each([
    {
      results: [result, result],
      next_cursor: null,
    },

    {
      results: [olderResult, result],
      next_cursor: null,
    },

    {
      results: [{
        ...result,
        check_id: otherCheckID,
      }],
      next_cursor: null,
    },

    {
      results: [result],
      next_cursor: cursor,
    },

    {
      results: [],
      next_cursor: cursor,
    },

    {
      results: null,
      next_cursor: null,
    },

    {
      results: [result],
    },

    {
      results: [],
      next_cursor: null,
      unexpected: "private information",
    },
  ])("rejects invalid history pages %#", async (payload) => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(payload),
    );

    await expect(
      api.getMonitoringHistory(checkID),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects pages exceeding the requested limit", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(history),
    );

    await expect(
      api.getMonitoringHistory(
        checkID,
        { limit: 1 },
      ),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects a repeated continuation cursor", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({
        results: [result],
        next_cursor: cursor,
      }),
    );

    await expect(
      api.getMonitoringHistory(
        checkID,
        { limit: 1, cursor },
      ),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });
});

describe("Monitoring read security", () => {
  it.each([
    400,
    401,
    403,
    404,
    405,
    409,
    500,
    503,
  ])("preserves sanitized HTTP failures %i", async (status) => {
    const {
      api,
      fetcher,
      unauthorized,
      captureUnauthorized,
    } = createTestClient();

    fetcher.mockImplementation(
      async () =>
        jsonResponse(
          {
            error: "private-monitoring-diagnostic",
          },
          status,
        ),
    );

    const operations = [
      api.listMonitoringChecks(),
      api.getMonitoringCheck(checkID),
      api.getMonitoringHistory(checkID),
    ];

    for (const operation of operations) {
      await expect(
        operation,
      ).rejects.toMatchObject({
        kind: "http",
        status,
        serverMessage: null,
      });
    }

    expect(fetcher).toHaveBeenCalledTimes(3);

    expect(
      captureUnauthorized,
    ).toHaveBeenCalledTimes(3);

    expect(
      unauthorized,
    ).toHaveBeenCalledTimes(
      status === 401 ? 3 : 0,
    );
  });

  it("rejects plaintext browser requests", async () => {
    vi.stubGlobal("window", {
      location: {
        protocol: "http:",
      },
    });

    const { api, fetcher } =
      createTestClient();

    await expect(
      api.listMonitoringChecks(),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    await expect(
      api.getMonitoringCheck(checkID),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    await expect(
      api.getMonitoringHistory(checkID),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it("allows authenticated HTTPS browser requests", async () => {
    vi.stubGlobal("window", {
      location: {
        protocol: "https:",
      },
    });

    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(collection),
    );

    await expect(
      api.listMonitoringChecks(),
    ).resolves.toEqual(collection);
  });

  it("rejects malformed JSON", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      new Response(
        "{invalid-json",
        {
          status: 200,
          headers: {
            "Content-Type": "application/json",
          },
        },
      ),
    );

    await expect(
      api.listMonitoringChecks(),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects non-JSON successful responses", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      new Response(
        JSON.stringify(collection),
        {
          status: 200,
          headers: {
            "Content-Type": "text/html",
          },
        },
      ),
    );

    await expect(
      api.listMonitoringChecks(),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects unexpected successful HTTP statuses", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(collection, 201),
    );

    await expect(
      api.listMonitoringChecks(),
    ).rejects.toMatchObject({
      kind: "http",
      status: 201,
    });
  });

  it("sanitizes transport failures", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockRejectedValue(
      new TypeError(
        "private transport diagnostic",
      ),
    );

    await expect(
      api.listMonitoringChecks(),
    ).rejects.toMatchObject({
      kind: "network",
      serverMessage: null,
    });

    expect(fetcher).toHaveBeenCalledOnce();
  });
});

describe("Monitoring read cancellation", () => {
  it("does not send already cancelled requests", async () => {
    const { api, fetcher } =
      createTestClient();

    const controller =
      new AbortController();

    controller.abort();

    const options = {
      signal: controller.signal,
    };

    await expect(
      api.listMonitoringChecks(options),
    ).rejects.toMatchObject({
      kind: "cancelled",
    });

    await expect(
      api.getMonitoringCheck(
        checkID,
        options,
      ),
    ).rejects.toMatchObject({
      kind: "cancelled",
    });

    await expect(
      api.getMonitoringHistory(
        checkID,
        {},
        options,
      ),
    ).rejects.toMatchObject({
      kind: "cancelled",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it("cancels active monitoring history retrieval", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockImplementation(
      pendingFetch,
    );

    const controller =
      new AbortController();

    const operation =
      api.getMonitoringHistory(
        checkID,
        {},
        {
          signal: controller.signal,
        },
      );

    const assertion =
      expect(operation).rejects.toMatchObject({
        kind: "cancelled",
      });

    controller.abort();

    await assertion;

    expect(fetcher).toHaveBeenCalledOnce();
  });

  it("enforces monitoring request timeouts", async () => {
    vi.useFakeTimers();

    const {
      api,
      fetcher,
      unauthorized,
    } = createTestClient(100);

    fetcher.mockImplementation(
      pendingFetch,
    );

    const operation =
      api.listMonitoringChecks();

    const assertion =
      expect(operation).rejects.toMatchObject({
        kind: "timeout",
      });

    await vi.advanceTimersByTimeAsync(100);

    await assertion;

    expect(fetcher).toHaveBeenCalledOnce();

    expect(
      unauthorized,
    ).not.toHaveBeenCalled();
  });
});

const mutationConfig: MonitoringCheckConfig = {
  name: "NAS HTTPS",
  type: "https",

  address: "192.168.1.10",
  port: 443,

  path: "/health",
  server_name: "nas.home.arpa",

  interval_seconds: 60,
  timeout_seconds: 5,
};

const createdCheck: MonitoringCheckStatus = {
  ...check,

  revision: "1",
  enabled: false,
  state: "disabled",
  latest_result: null,
};

const replacement: MonitoringUpdateRequest = {
  ...mutationConfig,

  name: "Updated NAS HTTPS",
  expected_revision: "3",
};

const updatedCheck: MonitoringCheckStatus = {
  ...check,

  name: replacement.name,
  revision: "4",
  updated_at: "2026-11-30T12:06:00Z",

  state: "unknown",
  latest_result: null,
};

const enabledCheck: MonitoringCheckStatus = {
  ...createdCheck,

  revision: "2",
  enabled: true,
  state: "unknown",
};

const deactivatedCheck: MonitoringCheckStatus = {
  ...check,

  revision: "4",
  enabled: false,
  state: "disabled",
  latest_result: null,
};

describe("Monitoring configuration creation", () => {
  it("creates a disabled check through protected management", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(createdCheck, 201),
    );

    await expect(
      api.createMonitoringCheck(
        mutationConfig,
      ),
    ).resolves.toEqual(createdCheck);

    expect(fetcher).toHaveBeenCalledOnce();

    expect(fetcher).toHaveBeenCalledWith(
      collectionPath,
      expect.objectContaining({
        method: "POST",
        credentials: "same-origin",
        mode: "same-origin",
        cache: "no-store",
        redirect: "error",

        headers: {
          Accept: "application/json",
          "Content-Type": "application/json",
          "X-RackOS-CSRF": "1",
        },

        body: JSON.stringify(
          mutationConfig,
        ),

        signal: expect.any(AbortSignal),
      }),
    );
  });

  it.each([
    { ...mutationConfig, enabled: true },
    { ...mutationConfig, id: checkID },
    {
      ...mutationConfig,
      expected_revision: "1",
    },
    { ...mutationConfig, port: 0 },
    {
      ...mutationConfig,
      address: "127.0.0.1",
    },
    { ...mutationConfig, type: "icmp" },
    { ...mutationConfig, path: undefined },
    null,
  ])("rejects invalid creation requests %#", async (payload) => {
    const { api, fetcher } =
      createTestClient();

    await expect(
      api.createMonitoringCheck(
        payload as MonitoringCheckConfig,
      ),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it.each([
    { ...createdCheck, revision: "2" },
    {
      ...createdCheck,
      enabled: true,
      state: "unknown",
    },
    { ...createdCheck, name: "Different name" },
    { ...createdCheck, port: 8443 },
    { ...createdCheck, latest_result: result },
  ])("rejects inconsistent creation responses %#", async (payload) => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(payload, 201),
    );

    await expect(
      api.createMonitoringCheck(
        mutationConfig,
      ),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("requires HTTP 201 for creation", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(createdCheck, 200),
    );

    await expect(
      api.createMonitoringCheck(
        mutationConfig,
      ),
    ).rejects.toMatchObject({
      kind: "http",
      status: 200,
    });
  });

  it("captures configuration before the asynchronous request", async () => {
    const { api, fetcher } =
      createTestClient();

    const requested = {
      ...mutationConfig,
    };

    fetcher.mockImplementation(
      async () => {
        requested.name = "Changed by caller";

        return jsonResponse(
          createdCheck,
          201,
        );
      },
    );

    await expect(
      api.createMonitoringCheck(requested),
    ).resolves.toEqual(createdCheck);

    expect(
      fetcher.mock.calls[0]?.[1]?.body,
    ).toBe(
      JSON.stringify(mutationConfig),
    );
  });
});

describe("Monitoring configuration replacement", () => {
  it("uses PUT with protected management and CSRF", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(updatedCheck),
    );

    await expect(
      api.updateMonitoringCheck(
        checkID,
        replacement,
      ),
    ).resolves.toEqual(updatedCheck);

    expect(fetcher).toHaveBeenCalledWith(
      detailPath,
      expect.objectContaining({
        method: "PUT",
        credentials: "same-origin",
        mode: "same-origin",
        cache: "no-store",
        redirect: "error",

        headers: {
          Accept: "application/json",
          "Content-Type": "application/json",
          "X-RackOS-CSRF": "1",
        },

        body: JSON.stringify(replacement),
      }),
    );
  });

  it("accepts an authorized no-op replacement", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(check),
    );

    await expect(
      api.updateMonitoringCheck(
        checkID,
        {
          ...mutationConfig,
          expected_revision: "3",
        },
      ),
    ).resolves.toEqual(check);
  });

  it("accepts a replacement of a disabled check", async () => {
    const { api, fetcher } =
      createTestClient();

    const response: MonitoringCheckStatus = {
      ...updatedCheck,

      enabled: false,
      state: "disabled",
    };

    fetcher.mockResolvedValue(
      jsonResponse(response),
    );

    await expect(
      api.updateMonitoringCheck(
        checkID,
        replacement,
      ),
    ).resolves.toEqual(response);
  });

  it("preserves revisions above MAX_SAFE_INTEGER", async () => {
    const { api, fetcher } =
      createTestClient();

    const preciseRequest = {
      ...replacement,
      expected_revision: "9007199254740992",
    };

    const preciseResponse = {
      ...updatedCheck,
      revision: "9007199254740993",
    };

    fetcher.mockResolvedValue(
      jsonResponse(preciseResponse),
    );

    await expect(
      api.updateMonitoringCheck(
        checkID,
        preciseRequest,
      ),
    ).resolves.toEqual(preciseResponse);

    expect(
      fetcher.mock.calls[0]?.[1]?.body,
    ).toBe(JSON.stringify(preciseRequest));
  });

  it("accepts a no-op at the maximum int64 revision", async () => {
    const { api, fetcher } =
      createTestClient();

    const revision = "9223372036854775807";

    const response = {
      ...updatedCheck,
      revision,
    };

    fetcher.mockResolvedValue(
      jsonResponse(response),
    );

    await expect(
      api.updateMonitoringCheck(
        checkID,
        {
          ...replacement,
          expected_revision: revision,
        },
      ),
    ).resolves.toEqual(response);
  });

  it.each([
    {
      ...replacement,
      expected_revision: "0",
    },
    {
      ...replacement,
      expected_revision: "01",
    },
    {
      ...replacement,
      expected_revision: 3,
    },
    {
      ...replacement,
      expected_revision: undefined,
    },
    {
      ...replacement,
      expected_revision: "9223372036854775808",
    },
    { ...replacement, enabled: true },
    { ...replacement, id: checkID },
    { ...replacement, port: 65536 },
    null,
  ])("rejects invalid replacements %#", async (payload) => {
    const { api, fetcher } =
      createTestClient();

    await expect(
      api.updateMonitoringCheck(
        checkID,
        payload as MonitoringUpdateRequest,
      ),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it.each([
    { ...updatedCheck, id: otherCheckID },
    { ...updatedCheck, revision: "2" },
    { ...updatedCheck, revision: "5" },
    { ...updatedCheck, name: "Wrong name" },

    {
      ...updatedCheck,

      latest_result: {
        ...result,
        revision: "4",
        started_at: updatedCheck.updated_at,
        completed_at: updatedCheck.updated_at,
      },
    },
  ])("rejects inconsistent replacement responses %#", async (payload) => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(payload),
    );

    await expect(
      api.updateMonitoringCheck(
        checkID,
        replacement,
      ),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });
});

describe("Monitoring enable and disable operations", () => {
  it.each([
    {
      method: "enableMonitoringCheck",
      action: "enable",
      revision: "1",
      response: enabledCheck,
    },
    {
      method: "disableMonitoringCheck",
      action: "disable",
      revision: "3",
      response: deactivatedCheck,
    },
  ] as const)(
    "sends a secure $action request",
    async ({
      method,
      action,
      revision,
      response,
    }) => {
      const { api, fetcher } =
        createTestClient();

      fetcher.mockResolvedValue(
        jsonResponse(response),
      );

      await expect(
        api[method](
          checkID,
          revision,
        ),
      ).resolves.toEqual(response);

      expect(fetcher).toHaveBeenCalledOnce();

      expect(fetcher).toHaveBeenCalledWith(
        `${detailPath}/${action}`,
        expect.objectContaining({
          method: "POST",
          credentials: "same-origin",
          mode: "same-origin",
          cache: "no-store",
          redirect: "error",

          headers: {
            Accept: "application/json",
            "Content-Type": "application/json",
            "X-RackOS-CSRF": "1",
          },

          body: JSON.stringify({
            expected_revision: revision,
          }),
        }),
      );
    },
  );

  it("preserves the result of an already enabled check", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(check),
    );

    await expect(
      api.enableMonitoringCheck(
        checkID,
        "3",
      ),
    ).resolves.toEqual(check);
  });

  it("accepts an already disabled check", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(createdCheck),
    );

    await expect(
      api.disableMonitoringCheck(
        checkID,
        "1",
      ),
    ).resolves.toEqual(createdCheck);
  });

  it.each([
    createdCheck,
    { ...enabledCheck, id: otherCheckID },
    { ...enabledCheck, revision: "3" },
  ])("rejects inconsistent enable responses %#", async (payload) => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(payload),
    );

    await expect(
      api.enableMonitoringCheck(
        checkID,
        "1",
      ),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects a disable response that remains enabled", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(check),
    );

    await expect(
      api.disableMonitoringCheck(
        checkID,
        "3",
      ),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects retained current results after a revision change", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({
        ...check,
        revision: "4",

        latest_result: {
          ...result,
          revision: "4",
        },
      }),
    );

    await expect(
      api.enableMonitoringCheck(
        checkID,
        "3",
      ),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });
});

describe("Monitoring deletion", () => {
  it("uses DELETE with a revision query and no body", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      new Response(null, {
        status: 204,
      }),
    );

    await expect(
      api.deleteMonitoringCheck(
        checkID,
        "9007199254740993",
      ),
    ).resolves.toBeUndefined();

    expect(fetcher).toHaveBeenCalledOnce();

    expect(fetcher).toHaveBeenCalledWith(
      `${detailPath}?expected_revision=9007199254740993`,
      expect.objectContaining({
        method: "DELETE",
        credentials: "same-origin",
        mode: "same-origin",
        cache: "no-store",
        redirect: "error",

        headers: {
          Accept: "application/json",
          "X-RackOS-CSRF": "1",
        },

        signal: expect.any(AbortSignal),
      }),
    );

    expect(
      fetcher.mock.calls[0]?.[1]?.body,
    ).toBeUndefined();
  });

  it("rejects an unexpected successful status", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({}, 200),
    );

    await expect(
      api.deleteMonitoringCheck(
        checkID,
        "3",
      ),
    ).rejects.toMatchObject({
      kind: "http",
      status: 200,
    });
  });

  it("rejects an unexpected deletion response body", async () => {
    const { api, fetcher } =
      createTestClient();

    const response = new Response(null, {
      status: 204,
    });

    // Simulate a malformed transport response.
    // The native Response constructor normally
    // prevents bodies on HTTP 204 responses.
    vi.spyOn(
      response,
      "text",
    ).mockResolvedValue("unexpected");

    fetcher.mockResolvedValue(response);

    await expect(
      api.deleteMonitoringCheck(
        checkID,
        "3",
      ),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });
});

describe("Monitoring mutation security", () => {
  it.each([
    "",
    "invalid",
    "../devices",
    checkID.toUpperCase(),
    `${checkID}/enable`,
    `${checkID}?expected_revision=1`,
  ])("rejects invalid mutation identities %j", async (id) => {
    const { api, fetcher } =
      createTestClient();

    await expect(
      api.updateMonitoringCheck(
        id,
        replacement,
      ),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    await expect(
      api.enableMonitoringCheck(id, "3"),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    await expect(
      api.disableMonitoringCheck(id, "3"),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    await expect(
      api.deleteMonitoringCheck(id, "3"),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it.each([
    "",
    "0",
    "01",
    "-1",
    "+1",
    "3.0",
    "1e3",
    "3\n",
    "9223372036854775808",
    "3&expected_revision=4",
  ])("rejects invalid mutation revisions %j", async (revision) => {
    const { api, fetcher } =
      createTestClient();

    await expect(
      api.enableMonitoringCheck(
        checkID,
        revision,
      ),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    await expect(
      api.disableMonitoringCheck(
        checkID,
        revision,
      ),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    await expect(
      api.deleteMonitoringCheck(
        checkID,
        revision,
      ),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it.each([
    400,
    401,
    403,
    404,
    409,
    413,
    415,
    500,
    503,
  ])("preserves sanitized mutation failures %i", async (status) => {
    const {
      api,
      fetcher,
      unauthorized,
      captureUnauthorized,
    } = createTestClient();

    fetcher.mockImplementation(
      async () =>
        jsonResponse(
          {
            error: "private-monitoring-diagnostic",
          },
          status,
        ),
    );

    const operations = [
      () =>
        api.createMonitoringCheck(
          mutationConfig,
        ),

      () =>
        api.updateMonitoringCheck(
          checkID,
          replacement,
        ),

      () =>
        api.enableMonitoringCheck(
          checkID,
          "3",
        ),

      () =>
        api.disableMonitoringCheck(
          checkID,
          "3",
        ),

      () =>
        api.deleteMonitoringCheck(
          checkID,
          "3",
        ),
    ];

    for (const operation of operations) {
      await expect(
        operation(),
      ).rejects.toMatchObject({
        kind: "http",
        status,
        serverMessage: null,
      });
    }

    expect(fetcher).toHaveBeenCalledTimes(5);

    expect(
      captureUnauthorized,
    ).toHaveBeenCalledTimes(5);

    expect(
      unauthorized,
    ).toHaveBeenCalledTimes(
      status === 401 ? 5 : 0,
    );
  });

  it("rejects administrative mutations over plaintext", async () => {
    vi.stubGlobal("window", {
      location: {
        protocol: "http:",
      },
    });

    const { api, fetcher } =
      createTestClient();

    const operations = [
      () =>
        api.createMonitoringCheck(
          mutationConfig,
        ),

      () =>
        api.updateMonitoringCheck(
          checkID,
          replacement,
        ),

      () =>
        api.enableMonitoringCheck(
          checkID,
          "3",
        ),

      () =>
        api.disableMonitoringCheck(
          checkID,
          "3",
        ),

      () =>
        api.deleteMonitoringCheck(
          checkID,
          "3",
        ),
    ];

    for (const operation of operations) {
      await expect(
        operation(),
      ).rejects.toMatchObject({
        kind: "invalid-request",
      });
    }

    expect(fetcher).not.toHaveBeenCalled();
  });

  it("never automatically retries an uncertain mutation", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockRejectedValue(
      new TypeError(
        "private transport diagnostic",
      ),
    );

    await expect(
      api.updateMonitoringCheck(
        checkID,
        replacement,
      ),
    ).rejects.toMatchObject({
      kind: "network",
      serverMessage: null,
    });

    expect(fetcher).toHaveBeenCalledOnce();
  });
});

describe("Monitoring mutation cancellation", () => {
  it("does not send already cancelled mutations", async () => {
    const { api, fetcher } =
      createTestClient();

    const controller =
      new AbortController();

    controller.abort();

    const options = {
      signal: controller.signal,
    };

    const operations = [
      () =>
        api.createMonitoringCheck(
          mutationConfig,
          options,
        ),

      () =>
        api.updateMonitoringCheck(
          checkID,
          replacement,
          options,
        ),

      () =>
        api.enableMonitoringCheck(
          checkID,
          "3",
          options,
        ),

      () =>
        api.disableMonitoringCheck(
          checkID,
          "3",
          options,
        ),

      () =>
        api.deleteMonitoringCheck(
          checkID,
          "3",
          options,
        ),
    ];

    for (const operation of operations) {
      await expect(
        operation(),
      ).rejects.toMatchObject({
        kind: "cancelled",
      });
    }

    expect(fetcher).not.toHaveBeenCalled();
  });

  it("cancels an active replacement without retrying", async () => {
    const { api, fetcher } =
      createTestClient();

    fetcher.mockImplementation(
      pendingFetch,
    );

    const controller =
      new AbortController();

    const operation =
      api.updateMonitoringCheck(
        checkID,
        replacement,
        {
          signal: controller.signal,
        },
      );

    const assertion =
      expect(operation).rejects.toMatchObject({
        kind: "cancelled",
      });

    controller.abort();

    await assertion;

    expect(fetcher).toHaveBeenCalledOnce();
  });

  it("times out a deletion without retrying", async () => {
    vi.useFakeTimers();

    const { api, fetcher } =
      createTestClient(100);

    fetcher.mockImplementation(
      pendingFetch,
    );

    const operation =
      api.deleteMonitoringCheck(
        checkID,
        "3",
      );

    const assertion =
      expect(operation).rejects.toMatchObject({
        kind: "timeout",
      });

    await vi.advanceTimersByTimeAsync(100);

    await assertion;

    expect(fetcher).toHaveBeenCalledOnce();
  });
});
