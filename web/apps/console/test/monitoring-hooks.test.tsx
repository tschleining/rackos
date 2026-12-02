
// @vitest-environment jsdom

import type {
  PropsWithChildren,
} from "react";

import {
  act,
  cleanup,
  renderHook,
  waitFor,
} from "@testing-library/react";

import {
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";

import {
  afterEach,
  describe,
  expect,
  it,
  vi,
} from "vitest";

import {
  APIError,
  type MonitoringCheckStatus,
  type MonitoringHistoryResponse,
  type MonitoringListResponse,
  type MonitoringResult,
} from "@rackos/api-client";

import { api } from "../src/app/services";

import {
  monitoringKeys,
  MONITORING_HISTORY_PAGE_SIZE,
  useMonitoringChecks,
  useMonitoringCheck,
  useMonitoringHistory,
} from "../src/hooks/useMonitoring";

const checkID =
  "e2a104d8-9c72-4b31-8fa2-63001b24c9e8";

const otherCheckID =
  "00000000-0000-4000-8000-000000000001";

const cursor = "YWJj";
const secondCursor = "ZGVm";

function makeResult(
  identity: number,
  sequence: bigint,
): MonitoringResult {
  return {
    id:
      "00000000-0000-4000-8000-" +
      identity
        .toString(16)
        .padStart(12, "0"),

    check_id: checkID,

    revision: "3",

    sequence: sequence.toString(),

    started_at:
      "2026-11-30T12:05:01Z",

    completed_at:
      "2026-11-30T12:05:01.024Z",

    duration_millis: 24,

    classification: "success",

    http_status: 200,
  };
}

const firstPage: MonitoringHistoryResponse = {
  results: Array.from(
    {
      length: MONITORING_HISTORY_PAGE_SIZE,
    },
    (_, index) =>
      makeResult(
        index + 1,

        9007199254741042n -
          BigInt(index),
      ),
  ),

  next_cursor: cursor,
};

const olderResult: MonitoringResult = {
  ...makeResult(
    100,
    9007199254740992n,
  ),

  revision: "2",
};

const finalPage: MonitoringHistoryResponse = {
  results: [olderResult],

  next_cursor: null,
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

  created_at:
    "2026-11-30T12:00:00Z",

  updated_at:
    "2026-11-30T12:05:00Z",

  state: "healthy",

  latest_result: firstPage.results[0]!,
};

const otherCheck: MonitoringCheckStatus = {
  ...check,

  id: otherCheckID,
  revision: "1",

  name: "Secondary check",

  enabled: false,
  state: "disabled",
  latest_result: null,
};

const collection: MonitoringListResponse = {
  checks: [
    otherCheck,
    check,
  ],

  total: 2,
};

const clients: QueryClient[] = [];

function createHookEnvironment() {
  const client = new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
        gcTime: Infinity,

        refetchOnWindowFocus: false,
        refetchOnReconnect: false,

        // Observe every query state transition
        // during hook regression tests.
        notifyOnChangeProps: "all",
      },

      mutations: {
        retry: false,
      },
    },
  });

  clients.push(client);

  function Wrapper({
    children,
  }: PropsWithChildren) {
    return (
      <QueryClientProvider client={client}>
        {children}
      </QueryClientProvider>
    );
  }

  return {
    client,
    wrapper: Wrapper,
  };
}

afterEach(() => {
  cleanup();

  for (const client of clients) {
    client.clear();
  }

  clients.length = 0;

  vi.restoreAllMocks();
});

describe("Monitoring query keys", () => {
  it("isolates monitoring data from other management queries", () => {
    expect(
      monitoringKeys.list(),
    ).toEqual([
      "monitoring",
      "list",
    ]);

    expect(
      monitoringKeys.detail(checkID),
    ).toEqual([
      "monitoring",
      "detail",
      checkID,
    ]);

    expect(
      monitoringKeys.history(checkID),
    ).toEqual([
      "monitoring",
      "history",
      checkID,
    ]);
  });

  it("isolates individual check identities", () => {
    expect(
      monitoringKeys.detail(checkID),
    ).not.toEqual(
      monitoringKeys.detail(otherCheckID),
    );

    expect(
      monitoringKeys.history(checkID),
    ).not.toEqual(
      monitoringKeys.history(otherCheckID),
    );

    expect(
      monitoringKeys.detail(checkID),
    ).not.toEqual(
      monitoringKeys.history(checkID),
    );
  });
});

describe("Monitoring collection hook", () => {
  it("retrieves and caches the complete collection", async () => {
    const request = vi
      .spyOn(
        api,
        "listMonitoringChecks",
      )
      .mockResolvedValue(collection);

    const { client, wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () => useMonitoringChecks(),
      { wrapper },
    );

    await waitFor(() => {
      expect(
        result.current.isSuccess,
      ).toBe(true);
    });

    expect(
      result.current.data,
    ).toEqual(collection);

    expect(
      client.getQueryData(
        monitoringKeys.list(),
      ),
    ).toEqual(collection);

    expect(request).toHaveBeenCalledWith({
      signal: expect.any(AbortSignal),
    });
  });

  it("preserves an empty collection", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue({
      checks: [],
      total: 0,
    });

    const { wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () => useMonitoringChecks(),
      { wrapper },
    );

    await waitFor(() => {
      expect(
        result.current.isSuccess,
      ).toBe(true);
    });

    expect(
      result.current.data,
    ).toEqual({
      checks: [],
      total: 0,
    });
  });

  it("retains cached data when a refresh fails", async () => {
    const request = vi
      .spyOn(
        api,
        "listMonitoringChecks",
      )
      .mockResolvedValueOnce(collection)
      .mockRejectedValueOnce(
        new APIError(
          "network",
          "Management request failed",
        ),
      );

    const { wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () => useMonitoringChecks(),
      { wrapper },
    );

    await waitFor(() => {
      expect(
        result.current.isSuccess,
      ).toBe(true);
    });

    await act(async () => {
      await result.current.refetch();
    });

    await waitFor(() => {
      expect(
        result.current.isRefetchError,
      ).toBe(true);
    });

    expect(
      result.current.data,
    ).toEqual(collection);

    expect(request).toHaveBeenCalledTimes(2);
  });
});

describe("Monitoring detail hook", () => {
  it("retrieves the requested monitoring check", async () => {
    const request = vi
      .spyOn(
        api,
        "getMonitoringCheck",
      )
      .mockResolvedValue(check);

    const { client, wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () =>
        useMonitoringCheck(checkID),

      { wrapper },
    );

    await waitFor(() => {
      expect(
        result.current.isSuccess,
      ).toBe(true);
    });

    expect(
      result.current.data,
    ).toEqual(check);

    expect(request).toHaveBeenCalledWith(
      checkID,
      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(
      client.getQueryData(
        monitoringKeys.detail(checkID),
      ),
    ).toEqual(check);
  });

  it("refreshes previously cached configuration on mount", async () => {
    const updated: MonitoringCheckStatus = {
      ...check,

      name: "Updated NAS",

      revision: "4",
      state: "unknown",
      latest_result: null,
    };

    const request = vi
      .spyOn(
        api,
        "getMonitoringCheck",
      )
      .mockResolvedValue(updated);

    const { client, wrapper } =
      createHookEnvironment();

    client.setQueryData(
      monitoringKeys.detail(checkID),
      check,
    );

    const { result } = renderHook(
      () =>
        useMonitoringCheck(checkID),

      { wrapper },
    );

    await waitFor(() => {
      expect(
        result.current.data,
      ).toEqual(updated);
    });

    expect(request).toHaveBeenCalledOnce();
  });

  it("does not retrieve malformed check identities", () => {
    const request = vi.spyOn(
      api,
      "getMonitoringCheck",
    );

    const { wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () =>
        useMonitoringCheck("../devices"),

      { wrapper },
    );

    expect(
      result.current.fetchStatus,
    ).toBe("idle");

    expect(
      request,
    ).not.toHaveBeenCalled();
  });

  it("supports explicitly disabled queries", () => {
    const request = vi.spyOn(
      api,
      "getMonitoringCheck",
    );

    const { wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () =>
        useMonitoringCheck(
          checkID,
          false,
        ),

      { wrapper },
    );

    expect(
      result.current.fetchStatus,
    ).toBe("idle");

    expect(
      request,
    ).not.toHaveBeenCalled();
  });

  it("does not retry missing checks", async () => {
    const request = vi
      .spyOn(
        api,
        "getMonitoringCheck",
      )
      .mockRejectedValue(
        new APIError(
          "http",
          "Management request failed",
          404,
        ),
      );

    const { wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () =>
        useMonitoringCheck(checkID),

      { wrapper },
    );

    await waitFor(() => {
      expect(
        result.current.isError,
      ).toBe(true);
    });

    expect(
      result.current.error,
    ).toMatchObject({
      kind: "http",
      status: 404,
    });

    expect(request).toHaveBeenCalledOnce();
  });

  it("isolates cached configuration when the identity changes", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockImplementation(async (id) =>
      id === checkID
        ? check
        : otherCheck,
    );

    const { client, wrapper } =
      createHookEnvironment();

    const { result, rerender } = renderHook(
      ({ id }) =>
        useMonitoringCheck(id),

      {
        wrapper,

        initialProps: {
          id: checkID,
        },
      },
    );

    await waitFor(() => {
      expect(
        result.current.data,
      ).toEqual(check);
    });

    rerender({
      id: otherCheckID,
    });

    await waitFor(() => {
      expect(
        result.current.data,
      ).toEqual(otherCheck);
    });

    expect(
      client.getQueryData(
        monitoringKeys.detail(checkID),
      ),
    ).toEqual(check);

    expect(
      client.getQueryData(
        monitoringKeys.detail(otherCheckID),
      ),
    ).toEqual(otherCheck);
  });
});

describe("Monitoring history hook", () => {
  it("retrieves the initial history page", async () => {
    const request = vi
      .spyOn(
        api,
        "getMonitoringHistory",
      )
      .mockResolvedValue(firstPage);

    const { wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () =>
        useMonitoringHistory(checkID),

      { wrapper },
    );

    await waitFor(() => {
      expect(
        result.current.isSuccess,
      ).toBe(true);
    });

    expect(
      result.current.data?.pages,
    ).toEqual([firstPage]);

    expect(
      result.current.hasNextPage,
    ).toBe(true);

    expect(request).toHaveBeenCalledWith(
      checkID,

      {
        limit: MONITORING_HISTORY_PAGE_SIZE,
      },

      {
        signal: expect.any(AbortSignal),
      },
    );
  });

  it("loads additional history using the original cursor", async () => {
    const request = vi
      .spyOn(
        api,
        "getMonitoringHistory",
      )
      .mockResolvedValueOnce(firstPage)
      .mockResolvedValueOnce(finalPage);

    const { wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () =>
        useMonitoringHistory(checkID),

      { wrapper },
    );

    await waitFor(() => {
      expect(
        result.current.isSuccess,
      ).toBe(true);
    });

    await act(async () => {
      await result.current.fetchNextPage({
        throwOnError: true,
      });
    });

    await waitFor(() => {
      expect(
        result.current.data?.pages,
      ).toHaveLength(2);
    });

    expect(
      result.current.data?.pages,
    ).toEqual([
      firstPage,
      finalPage,
    ]);

    expect(
      result.current.hasNextPage,
    ).toBe(false);

    expect(request).toHaveBeenNthCalledWith(
      2,

      checkID,

      {
        limit: MONITORING_HISTORY_PAGE_SIZE,
        cursor,
      },

      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(
      result.current.data?.pages[1]
        ?.results[0]?.sequence,
    ).toBe("9007199254740992");
  });

  it("accepts empty execution history", async () => {
    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockResolvedValue({
      results: [],
      next_cursor: null,
    });

    const { wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () =>
        useMonitoringHistory(checkID),

      { wrapper },
    );

    await waitFor(() => {
      expect(
        result.current.isSuccess,
      ).toBe(true);
    });

    expect(
      result.current.data?.pages[0]
        ?.results,
    ).toEqual([]);

    expect(
      result.current.hasNextPage,
    ).toBe(false);
  });

  it.each([
    {
      name: "overlapping publication sequence",

      page: {
        results: [
          makeResult(
            100,
            9007199254740993n,
          ),
        ],

        next_cursor: null,
      },
    },
    {
      name: "newer publication sequence",

      page: {
        results: [
          makeResult(
            100,
            9007199254740994n,
          ),
        ],

        next_cursor: null,
      },
    },
    {
      name: "duplicate execution identity",

      page: {
        results: [
          {
            ...olderResult,

            id: firstPage.results[0]!.id,
          },
        ],

        next_cursor: null,
      },
    },
    {
      name: "different check identity",

      page: {
        results: [
          {
            ...olderResult,

            check_id: otherCheckID,
          },
        ],

        next_cursor: null,
      },
    },
    {
      name: "repeated continuation cursor",

      page: {
        results: Array.from(
          {
            length:
              MONITORING_HISTORY_PAGE_SIZE,
          },
          (_, index) =>
            makeResult(
              100 + index,

              9007199254740992n -
                BigInt(index),
            ),
        ),

        next_cursor: cursor,
      },
    },
  ])("rejects $name across pages", async ({ page }) => {
    vi.spyOn(
      api,
      "getMonitoringHistory",
    )
      .mockResolvedValueOnce(firstPage)
      .mockResolvedValueOnce(page);

    const { client, wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () =>
        useMonitoringHistory(checkID),

      { wrapper },
    );

    await waitFor(() => {
      expect(
        result.current.isSuccess,
      ).toBe(true);
    });

    await act(async () => {
      await result.current.fetchNextPage();
    });

    await waitFor(() => {
      expect(
        result.current.isFetchNextPageError,
      ).toBe(true);
    });

    expect(
      result.current.error,
    ).toMatchObject({
      kind: "invalid-response",
    });

    // Invalid continuation data must not
    // overwrite the previously valid page.
    expect(
      result.current.data?.pages,
    ).toEqual([firstPage]);

    expect(
      client.getQueryData(
        monitoringKeys.history(checkID),
      ),
    ).toMatchObject({
      pages: [firstPage],
    });
  });

  it("rejects a cursor cycle across multiple pages", async () => {
    const middlePage: MonitoringHistoryResponse = {
      results: Array.from(
        {
          length:
            MONITORING_HISTORY_PAGE_SIZE,
        },
        (_, index) =>
          makeResult(
            100 + index,

            9007199254740992n -
              BigInt(index),
          ),
      ),

      next_cursor: secondCursor,
    };

    const cyclicPage: MonitoringHistoryResponse = {
      results: Array.from(
        {
          length:
            MONITORING_HISTORY_PAGE_SIZE,
        },
        (_, index) =>
          makeResult(
            200 + index,

            9007199254740942n -
              BigInt(index),
          ),
      ),

      next_cursor: cursor,
    };

    vi.spyOn(
      api,
      "getMonitoringHistory",
    )
      .mockResolvedValueOnce(firstPage)
      .mockResolvedValueOnce(middlePage)
      .mockResolvedValueOnce(cyclicPage);

    const { wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () =>
        useMonitoringHistory(checkID),

      { wrapper },
    );

    await waitFor(() => {
      expect(
        result.current.isSuccess,
      ).toBe(true);
    });

    await act(async () => {
      await result.current.fetchNextPage({
        throwOnError: true,
      });
    });

    await waitFor(() => {
      expect(
        result.current.data?.pages,
      ).toHaveLength(2);
    });

    await act(async () => {
      await result.current.fetchNextPage();
    });

    await waitFor(() => {
      expect(
        result.current.isFetchNextPageError,
      ).toBe(true);
    });

    expect(
      result.current.data?.pages,
    ).toEqual([
      firstPage,
      middlePage,
    ]);
  });

  it("does not retrieve history for invalid identities", () => {
    const request = vi.spyOn(
      api,
      "getMonitoringHistory",
    );

    const { wrapper } =
      createHookEnvironment();

    const { result } = renderHook(
      () =>
        useMonitoringHistory("invalid"),

      { wrapper },
    );

    expect(
      result.current.fetchStatus,
    ).toBe("idle");

    expect(
      request,
    ).not.toHaveBeenCalled();
  });

  it("cancels history retrieval when the observer unmounts", async () => {
    let requestSignal:
      AbortSignal | undefined;

    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockImplementation(
      (
        _id,
        _query,
        options,
      ) => {
        requestSignal = options?.signal;

        return new Promise<
          MonitoringHistoryResponse
        >((_resolve, reject) => {
          requestSignal?.addEventListener(
            "abort",

            () =>
              reject(
                new APIError(
                  "cancelled",
                  "Request cancelled",
                ),
              ),

            { once: true },
          );
        });
      },
    );

    const { wrapper } =
      createHookEnvironment();

    const { unmount } = renderHook(
      () =>
        useMonitoringHistory(checkID),

      { wrapper },
    );

    await waitFor(() => {
      expect(
        requestSignal,
      ).toBeDefined();
    });

    expect(
      requestSignal?.aborted,
    ).toBe(false);

    unmount();

    await waitFor(() => {
      expect(
        requestSignal?.aborted,
      ).toBe(true);
    });
  });
});

describe("Monitoring cache isolation", () => {
  it("does not share monitoring data between independent query clients", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    )
      .mockResolvedValueOnce(collection)
      .mockResolvedValueOnce({
        checks: [],
        total: 0,
      });

    const first =
      createHookEnvironment();

    const second =
      createHookEnvironment();

    const previous = renderHook(
      () => useMonitoringChecks(),

      {
        wrapper: first.wrapper,
      },
    );

    await waitFor(() => {
      expect(
        previous.result.current.data,
      ).toEqual(collection);
    });

    const current = renderHook(
      () => useMonitoringChecks(),

      {
        wrapper: second.wrapper,
      },
    );

    await waitFor(() => {
      expect(
        current.result.current.data,
      ).toEqual({
        checks: [],
        total: 0,
      });
    });

    expect(
      first.client.getQueryData(
        monitoringKeys.list(),
      ),
    ).toEqual(collection);

    expect(
      second.client.getQueryData(
        monitoringKeys.list(),
      ),
    ).toEqual({
      checks: [],
      total: 0,
    });
  });
});
