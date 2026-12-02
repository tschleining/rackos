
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
  onlineManager,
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
  type MonitoringCheckConfig,
  type MonitoringCheckStatus,
  type MonitoringListResponse,
} from "@rackos/api-client";

import { api } from "../src/app/services";

import {
  monitoringKeys,
} from "../src/hooks/useMonitoring";

import {
  MonitoringMutationProvider,
  useMonitoringMutation,
  type MonitoringMutationCommand,
  type MonitoringMutationOutcome,
} from "../src/features/monitoring/MonitoringMutationProvider";

const checkID =
  "e2a104d8-9c72-4b31-8fa2-63001b24c9e8";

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

const disabledCheck: MonitoringCheckStatus = {
  ...config,

  id: checkID,
  revision: "1",

  enabled: false,

  created_at:
    "2026-11-30T12:00:00Z",

  updated_at:
    "2026-11-30T12:00:00Z",

  state: "disabled",

  latest_result: null,
};

const enabledCheck: MonitoringCheckStatus = {
  ...disabledCheck,

  revision: "2",

  enabled: true,

  updated_at:
    "2026-11-30T12:01:00Z",

  state: "unknown",
};

const updatedCheck: MonitoringCheckStatus = {
  ...enabledCheck,

  revision: "3",

  name: "Updated NAS HTTPS",

  updated_at:
    "2026-11-30T12:02:00Z",
};

const deactivatedCheck: MonitoringCheckStatus = {
  ...enabledCheck,

  revision: "3",

  enabled: false,

  updated_at:
    "2026-11-30T12:02:00Z",

  state: "disabled",
};

const emptyCollection: MonitoringListResponse = {
  checks: [],

  total: 0,
};

const enableCommand:
  MonitoringMutationCommand = {
    action: "enable",

    checkID,

    expectedRevision: "1",
  };

const deleteCommand:
  MonitoringMutationCommand = {
    action: "delete",

    checkID,

    expectedRevision: "2",
  };

const createCommand:
  MonitoringMutationCommand = {
    action: "create",

    config,
  };

const updateCommand:
  MonitoringMutationCommand = {
    action: "update",

    checkID,

    request: {
      ...config,

      name: updatedCheck.name,

      expected_revision: "2",
    },
  };

const disableCommand:
  MonitoringMutationCommand = {
    action: "disable",

    checkID,

    expectedRevision: "2",
  };

const clients: QueryClient[] = [];

function collectionOf(
  check: MonitoringCheckStatus,
): MonitoringListResponse {
  return {
    checks: [check],

    total: 1,
  };
}

function createEnvironment() {
  const client = new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
        gcTime: Infinity,

        refetchOnWindowFocus: false,
        refetchOnReconnect: false,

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
        <MonitoringMutationProvider>
          {children}
        </MonitoringMutationProvider>
      </QueryClientProvider>
    );
  }

  return {
    client,
    wrapper: Wrapper,
  };
}

function deferred<T>() {
  let resolve!: (
    value: T | PromiseLike<T>,
  ) => void;

  let reject!: (
    reason?: unknown,
  ) => void;

  const promise = new Promise<T>(
    (resolvePromise, rejectPromise) => {
      resolve = resolvePromise;
      reject = rejectPromise;
    },
  );

  return {
    promise,
    resolve,
    reject,
  };
}

function mockAuthoritativeState(
  check: MonitoringCheckStatus,
) {
  const list = vi
    .spyOn(
      api,
      "listMonitoringChecks",
    )
    .mockResolvedValue(
      collectionOf(check),
    );

  const detail = vi
    .spyOn(
      api,
      "getMonitoringCheck",
    )
    .mockResolvedValue(check);

  return {
    list,
    detail,
  };
}

afterEach(() => {
  cleanup();

  for (const client of clients) {
    client.clear();
  }

  clients.length = 0;

  vi.restoreAllMocks();

  onlineManager.setOnline(true);
});

describe("Monitoring mutation coordination", () => {
  it("starts without a pending operation", () => {
    const { wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    expect(result.current.phase).toBe(
      "idle",
    );

    expect(
      result.current.busy,
    ).toBe(false);

    expect(
      result.current.needsRefresh,
    ).toBe(false);

    expect(
      result.current.outcome,
    ).toBeNull();
  });

  it("creates a check and retrieves authoritative state", async () => {
    const create = vi
      .spyOn(
        api,
        "createMonitoringCheck",
      )
      .mockResolvedValue(
        disabledCheck,
      );

    const { list, detail } =
      mockAuthoritativeState(
        disabledCheck,
      );

    const { client, wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await expect(
        result.current.submit(
          createCommand,
        ),
      ).resolves.toEqual({
        kind: "committed",

        action: "create",

        checkID,
      });
    });

    expect(create).toHaveBeenCalledWith(
      config,

      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(list).toHaveBeenCalledOnce();

    expect(detail).toHaveBeenCalledWith(
      checkID,

      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(
      client.getQueryData(
        monitoringKeys.list(),
      ),
    ).toEqual(
      collectionOf(disabledCheck),
    );

    expect(
      client.getQueryData(
        monitoringKeys.detail(checkID),
      ),
    ).toEqual(disabledCheck);

    expect(result.current.phase).toBe(
      "idle",
    );
  });

  it("uses the reviewed configuration and expected revision", async () => {
    const update = vi
      .spyOn(
        api,
        "updateMonitoringCheck",
      )
      .mockResolvedValue(updatedCheck);

    mockAuthoritativeState(
      updatedCheck,
    );

    const { wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        updateCommand,
      );
    });

    expect(update).toHaveBeenCalledWith(
      checkID,

      {
        ...config,

        name: updatedCheck.name,

        expected_revision: "2",
      },

      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(update).toHaveBeenCalledOnce();
  });

  it("supports explicit disable operations", async () => {
    const disable = vi
      .spyOn(
        api,
        "disableMonitoringCheck",
      )
      .mockResolvedValue(
        deactivatedCheck,
      );

    mockAuthoritativeState(
      deactivatedCheck,
    );

    const { wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        disableCommand,
      );
    });

    expect(disable).toHaveBeenCalledWith(
      checkID,

      "2",

      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(
      result.current.outcome,
    ).toEqual({
      kind: "committed",

      action: "disable",

      checkID,
    });
  });

  it("does not substitute mutation results for authoritative reads", async () => {
    const enable = vi
      .spyOn(
        api,
        "enableMonitoringCheck",
      )
      .mockResolvedValue(enabledCheck);

    // Simulate an additional administrative
    // change after the original commit.
    const authoritative: MonitoringCheckStatus = {
      ...updatedCheck,
    };

    mockAuthoritativeState(
      authoritative,
    );

    const { client, wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        enableCommand,
      );
    });

    expect(enable).toHaveBeenCalledOnce();

    expect(
      client.getQueryData(
        monitoringKeys.detail(checkID),
      ),
    ).toEqual(authoritative);

    expect(
      client.getQueryData(
        monitoringKeys.list(),
      ),
    ).toEqual(
      collectionOf(authoritative),
    );
  });

  it("rejects duplicate synchronous submissions", async () => {
    const pending =
      deferred<MonitoringCheckStatus>();

    const enable = vi
      .spyOn(
        api,
        "enableMonitoringCheck",
      )
      .mockReturnValue(
        pending.promise,
      );

    const remove = vi.spyOn(
      api,
      "deleteMonitoringCheck",
    );

    mockAuthoritativeState(
      enabledCheck,
    );

    const { wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    let operation!:
      Promise<
        MonitoringMutationOutcome | null
      >;

    act(() => {
      operation =
        result.current.submit(
          enableCommand,
        );
    });

    await waitFor(() => {
      expect(enable).toHaveBeenCalledOnce();
    });

    expect(
      result.current.busy,
    ).toBe(true);

    await act(async () => {
      await expect(
        result.current.submit(
          enableCommand,
        ),
      ).resolves.toBeNull();

      await expect(
        result.current.submit(
          deleteCommand,
        ),
      ).resolves.toBeNull();
    });

    expect(
      remove,
    ).not.toHaveBeenCalled();

    await act(async () => {
      pending.resolve(enabledCheck);

      await operation;
    });

    expect(enable).toHaveBeenCalledOnce();

    expect(result.current.phase).toBe(
      "idle",
    );
  });

  it("preserves the submission lock during authoritative refresh", async () => {
    const pending =
      deferred<MonitoringListResponse>();

    vi.spyOn(
      api,
      "enableMonitoringCheck",
    ).mockResolvedValue(enabledCheck);

    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockReturnValue(
      pending.promise,
    );

    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue(enabledCheck);

    const remove = vi.spyOn(
      api,
      "deleteMonitoringCheck",
    );

    const { wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    let operation!:
      Promise<
        MonitoringMutationOutcome | null
      >;

    act(() => {
      operation =
        result.current.submit(
          enableCommand,
        );
    });

    await waitFor(() => {
      expect(
        result.current.phase,
      ).toBe("refreshing");
    });

    await act(async () => {
      await expect(
        result.current.submit(
          deleteCommand,
        ),
      ).resolves.toBeNull();
    });

    expect(
      remove,
    ).not.toHaveBeenCalled();

    await act(async () => {
      pending.resolve(
        collectionOf(enabledCheck),
      );

      await operation;
    });

    expect(result.current.phase).toBe(
      "idle",
    );
  });
});

describe("Monitoring cache recovery", () => {
  it("cancels stale reads and invalidates retained history", async () => {
    vi.spyOn(
      api,
      "enableMonitoringCheck",
    ).mockResolvedValue(enabledCheck);

    mockAuthoritativeState(
      enabledCheck,
    );

    const { client, wrapper } =
      createEnvironment();

    const historyKey =
      monitoringKeys.history(checkID);

    const deviceKey = [
      "devices",
      "list",
    ] as const;

    client.setQueryData(
      historyKey,
      {
        pages: [],
        pageParams: [],
      },
    );

    client.setQueryData(
      deviceKey,
      "Unrelated cached device data",
    );

    const pending =
      deferred<MonitoringCheckStatus>();

    let previousSignal:
      AbortSignal | undefined;

    const previousRead =
      client.fetchQuery({
        queryKey:
          monitoringKeys.detail(checkID),

        queryFn: ({ signal }) => {
          previousSignal = signal;

          return pending.promise;
        },
      });

    const settled =
      previousRead.catch(
        () => undefined,
      );

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        enableCommand,
      );
    });

    expect(
      previousSignal?.aborted,
    ).toBe(true);

    await settled;

    // Simulate an obsolete transport
    // completing despite cancellation.
    pending.resolve(disabledCheck);

    await act(async () => {
      await Promise.resolve();
    });

    expect(
      client.getQueryData(
        monitoringKeys.detail(checkID),
      ),
    ).toEqual(enabledCheck);

    expect(
      client.getQueryState(historyKey)
        ?.isInvalidated,
    ).toBe(true);

    expect(
      client.getQueryData(deviceKey),
    ).toBe(
      "Unrelated cached device data",
    );

    expect(
      client.getQueryState(deviceKey)
        ?.isInvalidated,
    ).toBe(false);
  });

  it("recovers after a revision conflict without replaying the mutation", async () => {
    const conflict =
      new APIError(
        "http",
        "Management request failed",
        409,
      );

    const enable = vi
      .spyOn(
        api,
        "enableMonitoringCheck",
      )
      .mockRejectedValue(conflict);

    mockAuthoritativeState(
      updatedCheck,
    );

    const { client, wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        enableCommand,
      );
    });

    expect(
      result.current.outcome,
    ).toEqual({
      kind: "failed",

      action: "enable",

      error: conflict,
    });

    expect(
      client.getQueryData(
        monitoringKeys.detail(checkID),
      ),
    ).toEqual(updatedCheck);

    expect(enable).toHaveBeenCalledOnce();

    expect(result.current.phase).toBe(
      "idle",
    );
  });

  it("blocks additional mutations when recovery fails", async () => {
    const enable = vi
      .spyOn(
        api,
        "enableMonitoringCheck",
      )
      .mockResolvedValue(enabledCheck);

    const list = vi
      .spyOn(
        api,
        "listMonitoringChecks",
      )
      .mockRejectedValue(
        new APIError(
          "network",
          "Management request failed",
        ),
      );

    const detail = vi
      .spyOn(
        api,
        "getMonitoringCheck",
      )
      .mockResolvedValue(enabledCheck);

    const { wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        enableCommand,
      );
    });

    expect(result.current.phase).toBe(
      "refresh-required",
    );

    expect(
      result.current.needsRefresh,
    ).toBe(true);

    // The commit was confirmed even though
    // authoritative refresh failed.
    expect(
      result.current.outcome?.kind,
    ).toBe("committed");

    await act(async () => {
      await expect(
        result.current.submit(
          enableCommand,
        ),
      ).resolves.toBeNull();
    });

    expect(enable).toHaveBeenCalledOnce();

    list.mockResolvedValue(
      collectionOf(enabledCheck),
    );

    await act(async () => {
      await expect(
        result.current.refresh(),
      ).resolves.toBe(true);
    });

    expect(detail).toHaveBeenCalledOnce();

    expect(
      result.current.needsRefresh,
    ).toBe(false);

    expect(result.current.phase).toBe(
      "idle",
    );

    expect(enable).toHaveBeenCalledOnce();
  });

  it("does not unlock inconsistent authoritative revisions", async () => {
    vi.spyOn(
      api,
      "enableMonitoringCheck",
    ).mockResolvedValue(enabledCheck);

    const { list } =
      mockAuthoritativeState(
        updatedCheck,
      );

    list.mockResolvedValue(
      collectionOf(enabledCheck),
    );

    const { wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        enableCommand,
      );
    });

    expect(
      result.current.needsRefresh,
    ).toBe(true);

    list.mockResolvedValue(
      collectionOf(updatedCheck),
    );

    await act(async () => {
      await expect(
        result.current.refresh(),
      ).resolves.toBe(true);
    });

    expect(result.current.phase).toBe(
      "idle",
    );
  });

  it("refreshes the collection after uncertain creation", async () => {
    const create = vi
      .spyOn(
        api,
        "createMonitoringCheck",
      )
      .mockRejectedValue(
        new APIError(
          "timeout",
          "Management request timed out",
        ),
      );

    const list = vi
      .spyOn(
        api,
        "listMonitoringChecks",
      )
      .mockResolvedValue(
        collectionOf(disabledCheck),
      );

    const detail = vi.spyOn(
      api,
      "getMonitoringCheck",
    );

    const { client, wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        createCommand,
      );
    });

    expect(create).toHaveBeenCalledOnce();

    expect(list).toHaveBeenCalledOnce();

    expect(
      detail,
    ).not.toHaveBeenCalled();

    expect(
      result.current.outcome?.kind,
    ).toBe("failed");

    expect(
      client.getQueryData(
        monitoringKeys.list(),
      ),
    ).toEqual(
      collectionOf(disabledCheck),
    );

    expect(result.current.phase).toBe(
      "idle",
    );
  });

  it("recovers a deleted check using authoritative absence", async () => {
    const remove = vi
      .spyOn(
        api,
        "deleteMonitoringCheck",
      )
      .mockResolvedValue(undefined);

    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue(
      emptyCollection,
    );

    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockRejectedValue(
      new APIError(
        "http",
        "Management request failed",
        404,
      ),
    );

    const { client, wrapper } =
      createEnvironment();

    const historyKey =
      monitoringKeys.history(checkID);

    client.setQueryData(
      historyKey,
      {
        pages: [],
        pageParams: [],
      },
    );

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        deleteCommand,
      );
    });

    expect(remove).toHaveBeenCalledWith(
      checkID,

      "2",

      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(
      client.getQueryData(historyKey),
    ).toBeUndefined();

    expect(
      client.getQueryData(
        monitoringKeys.list(),
      ),
    ).toEqual(emptyCollection);

    expect(result.current.phase).toBe(
      "idle",
    );

    expect(
      result.current.outcome,
    ).toEqual({
      kind: "committed",

      action: "delete",

      checkID,
    });
  });

  it("does not accept a missing detail when the collection still contains the check", async () => {
    vi.spyOn(
      api,
      "deleteMonitoringCheck",
    ).mockResolvedValue(undefined);

    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue(
      collectionOf(enabledCheck),
    );

    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockRejectedValue(
      new APIError(
        "http",
        "Management request failed",
        404,
      ),
    );

    const { wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        deleteCommand,
      );
    });

    expect(
      result.current.needsRefresh,
    ).toBe(true);
  });
});

describe("Monitoring mutation connectivity", () => {
  it("does not submit or queue offline operations", async () => {
    onlineManager.setOnline(false);

    const enable = vi.spyOn(
      api,
      "enableMonitoringCheck",
    );

    const list = vi.spyOn(
      api,
      "listMonitoringChecks",
    );

    const { wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await expect(
        result.current.submit(
          enableCommand,
        ),
      ).resolves.toEqual({
        kind: "not-submitted",

        action: "enable",

        reason: "offline",
      });
    });

    expect(
      enable,
    ).not.toHaveBeenCalled();

    expect(
      list,
    ).not.toHaveBeenCalled();

    await act(async () => {
      onlineManager.setOnline(true);

      await Promise.resolve();
    });

    expect(
      enable,
    ).not.toHaveBeenCalled();
  });

  it("interrupts recovery when connectivity is lost", async () => {
    vi.spyOn(
      api,
      "enableMonitoringCheck",
    ).mockResolvedValue(enabledCheck);

    const pending =
      deferred<MonitoringListResponse>();

    let refreshSignal:
      AbortSignal | undefined;

    const list = vi
      .spyOn(
        api,
        "listMonitoringChecks",
      )
      .mockImplementation(
        (options) => {
          refreshSignal =
            options?.signal;

          return pending.promise;
        },
      );

    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue(enabledCheck);

    const { wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    let operation!:
      Promise<
        MonitoringMutationOutcome | null
      >;

    act(() => {
      operation =
        result.current.submit(
          enableCommand,
        );
    });

    await waitFor(() => {
      expect(list).toHaveBeenCalledOnce();
    });

    await act(async () => {
      onlineManager.setOnline(false);

      await operation;
    });

    expect(
      refreshSignal?.aborted,
    ).toBe(true);

    expect(
      result.current.needsRefresh,
    ).toBe(true);

    pending.resolve(
      collectionOf(enabledCheck),
    );

    await act(async () => {
      onlineManager.setOnline(true);
    });

    list.mockResolvedValue(
      collectionOf(enabledCheck),
    );

    await act(async () => {
      await expect(
        result.current.refresh(),
      ).resolves.toBe(true);
    });

    expect(result.current.phase).toBe(
      "idle",
    );
  });
});

describe("Monitoring session lifecycle", () => {
  it("cancels active mutations when the coordinator unmounts", async () => {
    const pending =
      deferred<MonitoringCheckStatus>();

    let mutationSignal:
      AbortSignal | undefined;

    const enable = vi
      .spyOn(
        api,
        "enableMonitoringCheck",
      )
      .mockImplementation(
        (
          _id,
          _revision,
          options,
        ) => {
          mutationSignal =
            options?.signal;

          // Deliberately ignore cancellation.
          return pending.promise;
        },
      );

    const list = vi.spyOn(
      api,
      "listMonitoringChecks",
    );

    const { wrapper } =
      createEnvironment();

    const { result, unmount } =
      renderHook(
        useMonitoringMutation,
        { wrapper },
      );

    let operation!:
      Promise<
        MonitoringMutationOutcome | null
      >;

    act(() => {
      operation =
        result.current.submit(
          enableCommand,
        );
    });

    await waitFor(() => {
      expect(enable).toHaveBeenCalledOnce();
    });

    expect(
      mutationSignal?.aborted,
    ).toBe(false);

    unmount();

    expect(
      mutationSignal?.aborted,
    ).toBe(true);

    pending.resolve(enabledCheck);

    await expect(
      operation,
    ).resolves.toBeNull();

    // A retired operation must not
    // initiate new management requests.
    expect(
      list,
    ).not.toHaveBeenCalled();
  });

  it("keeps independent coordinators isolated", async () => {
    vi.spyOn(
      api,
      "enableMonitoringCheck",
    ).mockResolvedValue(enabledCheck);

    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockRejectedValue(
      new APIError(
        "network",
        "Management request failed",
      ),
    );

    const first =
      createEnvironment();

    const second =
      createEnvironment();

    const previous = renderHook(
      useMonitoringMutation,

      {
        wrapper: first.wrapper,
      },
    );

    const current = renderHook(
      useMonitoringMutation,

      {
        wrapper: second.wrapper,
      },
    );

    await act(async () => {
      await previous.result.current.submit(
        enableCommand,
      );
    });

    expect(
      previous.result.current.needsRefresh,
    ).toBe(true);

    expect(
      current.result.current.phase,
    ).toBe("idle");

    expect(
      current.result.current.outcome,
    ).toBeNull();
  });
});

describe("Monitoring creation review enforcement", () => {
  it("enforces uncertain creation review independently of UI controls", async () => {
    const create = vi
      .spyOn(
        api,
        "createMonitoringCheck",
      )
      .mockRejectedValue(
        new APIError(
          "timeout",
          "Management request timed out",
        ),
      );

    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue(
      collectionOf(disabledCheck),
    );

    const enable = vi
      .spyOn(
        api,
        "enableMonitoringCheck",
      )
      .mockResolvedValue(
        enabledCheck,
      );

    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue(
      enabledCheck,
    );

    const { wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        createCommand,
      );
    });

    // Authoritative recovery succeeded,
    // but uncertain creation still requires
    // explicit collection acknowledgment.
    expect(
      result.current.phase,
    ).toBe("idle");

    expect(
      result.current.outcome?.kind,
    ).toBe("failed");

    act(() => {
      result.current.clearOutcome();
    });

    expect(
      result.current.outcome?.kind,
    ).toBe("failed");

    await act(async () => {
      await expect(
        result.current.submit(
          createCommand,
        ),
      ).resolves.toBeNull();

      await expect(
        result.current.submit(
          enableCommand,
        ),
      ).resolves.toBeNull();
    });

    expect(create).toHaveBeenCalledOnce();

    expect(enable).not.toHaveBeenCalled();

    act(() => {
      expect(
        result.current
          .acknowledgeCreationReview(),
      ).toBe(true);
    });

    expect(
      result.current.outcome,
    ).toBeNull();
  });

  it("rejects acknowledgment of an invalidated collection", async () => {
    vi.spyOn(
      api,
      "createMonitoringCheck",
    ).mockRejectedValue(
      new APIError(
        "timeout",
        "Management request timed out",
      ),
    );

    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue(
      collectionOf(disabledCheck),
    );

    const { client, wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        createCommand,
      );

      await client.invalidateQueries({
        queryKey:
          monitoringKeys.list(),

        exact: true,

        refetchType: "none",
      });
    });

    act(() => {
      expect(
        result.current
          .acknowledgeCreationReview(),
      ).toBe(false);
    });

    expect(
      result.current.outcome?.kind,
    ).toBe("failed");

    await act(async () => {
      await client.fetchQuery({
        queryKey:
          monitoringKeys.list(),

        queryFn: ({ signal }) =>
          api.listMonitoringChecks({
            signal,
          }),

        staleTime: 0,

        retry: false,
      });
    });

    act(() => {
      expect(
        result.current
          .acknowledgeCreationReview(),
      ).toBe(true);
    });

    expect(
      result.current.outcome,
    ).toBeNull();
  });

  it("does not allow acknowledgment while offline", async () => {
    vi.spyOn(
      api,
      "createMonitoringCheck",
    ).mockRejectedValue(
      new APIError(
        "timeout",
        "Management request timed out",
      ),
    );

    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue(
      collectionOf(disabledCheck),
    );

    const { wrapper } =
      createEnvironment();

    const { result } = renderHook(
      useMonitoringMutation,
      { wrapper },
    );

    await act(async () => {
      await result.current.submit(
        createCommand,
      );
    });

    act(() => {
      onlineManager.setOnline(false);

      expect(
        result.current
          .acknowledgeCreationReview(),
      ).toBe(false);
    });

    expect(
      result.current.outcome?.kind,
    ).toBe("failed");
  });
});
