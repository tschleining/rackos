
// @vitest-environment jsdom

import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";

import {
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";

import {
  MemoryRouter,
  Route,
  Routes,
} from "react-router";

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
  type MonitoringResult,
} from "@rackos/api-client";

import { api } from "../src/app/services";

import {
  MonitoringPage,
} from "../src/pages/MonitoringPage";

import {
  MonitoringDetailPage,
} from "../src/pages/MonitoringDetailPage";

import {
  monitoringKeys,
  MONITORING_HISTORY_PAGE_SIZE,
} from "../src/hooks/useMonitoring";

import {
  MonitoringMutationProvider,
} from "../src/features/monitoring/MonitoringMutationProvider";

import {
  MonitoringLayout,
} from "../src/layouts/MonitoringLayout";

const checkID =
  "00000000-0000-4000-8000-000000000001";

const cursor = "YWJj";

function makeResult(
  identity: number,
  sequence: bigint,
  revision = "3",
): MonitoringResult {
  return {
    id:
      "00000000-0000-4000-8000-" +
      identity.toString(16).padStart(12, "0"),

    check_id: checkID,

    revision,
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

const latest = makeResult(
  100,
  9007199254741042n,
);

const older = makeResult(
  200,
  9007199254740992n,
  "2",
);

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

  latest_result: latest,
};

const emptyHistory: MonitoringHistoryResponse = {
  results: [],
  next_cursor: null,
};

const firstPage: MonitoringHistoryResponse = {
  results: Array.from(
    {
      length:
        MONITORING_HISTORY_PAGE_SIZE,
    },
    (_, index) =>
      makeResult(
        100 + index,

        9007199254741042n -
          BigInt(index),
      ),
  ),

  next_cursor: cursor,
};

const secondPage: MonitoringHistoryResponse = {
  results: [older],
  next_cursor: null,
};

const clients: QueryClient[] = [];

function renderDetail(
  path = `/monitoring/${checkID}`,
  cachedCheck?: MonitoringCheckStatus,
) {
  const client = new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
        gcTime: Infinity,

        refetchOnWindowFocus: false,
        refetchOnReconnect: false,

        notifyOnChangeProps: "all",
      },
    },
  });

  clients.push(client);

  if (cachedCheck !== undefined) {
    client.setQueryData(
      monitoringKeys.detail(
        cachedCheck.id,
      ),

      cachedCheck,
    );
  }


  const view = render(
    <QueryClientProvider client={client}>
      <MonitoringMutationProvider>
        <MemoryRouter initialEntries={[path]}>
          <Routes>
            <Route
              path="/monitoring"
              element={<MonitoringLayout />}
            >
              <Route
                index
                element={<MonitoringPage />}
              />

              <Route
                path=":checkId"
                element={<MonitoringDetailPage />}
              />
            </Route>
          </Routes>
        </MemoryRouter>
      </MonitoringMutationProvider>
    </QueryClientProvider>,
  );
  return {
    ...view,
    client,
  };
}

function historySection() {
  return within(
    screen.getByRole("region", {
      name: "Execution history",
    }),
  );
}

function notFoundError() {
  return new APIError(
    "http",
    "Management request failed",
    404,
  );
}

afterEach(() => {
  cleanup();

  for (const client of clients) {
    client.clear();
  }

  clients.length = 0;

  vi.restoreAllMocks();
});

describe("Monitoring detail routing", () => {
  it("rejects invalid route identities before requesting data", () => {
    const detail = vi.spyOn(
      api,
      "getMonitoringCheck",
    );

    const history = vi.spyOn(
      api,
      "getMonitoringHistory",
    );

    const { client } =
      renderDetail("/monitoring/invalid");

    expect(
      screen.getByRole("heading", {
        name: "Invalid monitoring check ID",
      }),
    ).toBeTruthy();

    expect(detail).not.toHaveBeenCalled();
    expect(history).not.toHaveBeenCalled();

    expect(
      client.getQueryCache().getAll(),
    ).toHaveLength(0);
  });

  it("navigates from the overview and back", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue({
      checks: [check],
      total: 1,
    });

    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue(check);

    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockResolvedValue(emptyHistory);

    renderDetail("/monitoring");

    fireEvent.click(
      await screen.findByRole("link", {
        name: check.name,
      }),
    );

    await screen.findByRole("heading", {
      name: check.name,
    });

    fireEvent.click(
      screen.getByRole("link", {
        name: "Back to monitoring",
      }),
    );

    expect(
      await screen.findByRole("link", {
        name: check.name,
      }),
    ).toBeTruthy();
  });
});

describe("Monitoring detail information", () => {
  it("renders the current check and complete configuration", async () => {
    const request = vi
      .spyOn(
        api,
        "getMonitoringCheck",
      )
      .mockResolvedValue(check);

    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockResolvedValue(emptyHistory);

    renderDetail();

    await screen.findByRole("heading", {
      name: check.name,
    });

    const configuration = within(
      screen.getByRole("region", {
        name: "Configuration",
      }),
    );

    for (const value of [
      "192.168.1.10",
      "443",
      "/health",
      "nas.home.arpa",
      "60 seconds",
      "5 seconds",
    ]) {
      expect(
        configuration.getByText(value),
      ).toBeTruthy();
    }

    expect(request).toHaveBeenCalledWith(
      checkID,
      {
        signal: expect.any(AbortSignal),
      },
    );
  });

  it("preserves precise result sequence strings", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue(check);

    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockResolvedValue(emptyHistory);

    renderDetail();

    await screen.findByRole("heading", {
      name: check.name,
    });

    const execution = within(
      screen.getByRole("region", {
        name: "Latest execution",
      }),
    );

    expect(
      execution.getByText(
        "9007199254741042",
      ),
    ).toBeTruthy();

    expect(
      execution.getByText("24 ms"),
    ).toBeTruthy();
  });

  it("preserves unknown health despite a successful latest execution", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue({
      ...check,
      state: "unknown",
    });

    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockResolvedValue(emptyHistory);

    renderDetail();

    await screen.findByRole("heading", {
      name: check.name,
    });

    expect(
      within(
        screen.getByRole("region", {
          name: "Current health",
        }),
      ).getByText("Unknown"),
    ).toBeTruthy();

    expect(
      within(
        screen.getByRole("region", {
          name: "Latest execution",
        }),
      ).getByText("Success"),
    ).toBeTruthy();
  });

  it("explains destination policy denial", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue({
      ...check,

      state: "unknown",

      latest_result: {
        ...latest,

        classification:
          "policy_denied",

        http_status: null,
      },
    });

    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockResolvedValue(emptyHistory);

    renderDetail();

    expect(
      await screen.findByText(
        /destination policy denied the latest execution/,
      ),
    ).toBeTruthy();
  });

  it("shows disabled checks without inventing results", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue({
      ...check,

      enabled: false,

      state: "disabled",

      latest_result: null,
    });

    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockResolvedValue(emptyHistory);

    renderDetail();

    expect(
      await screen.findByText(
        "No current execution result",
      ),
    ).toBeTruthy();

    expect(
      screen.getByText(
        /Earlier results may remain available/,
      ),
    ).toBeTruthy();
  });

  it("shows target IP verification when no TLS server name is configured", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue({
      ...check,
      server_name: "",
    });

    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockResolvedValue(emptyHistory);

    renderDetail();

    expect(
      await screen.findByText(
        "Target IP verification",
      ),
    ).toBeTruthy();
  });

  it("omits HTTP and TLS settings for TCP checks", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue({
      ...check,

      type: "tcp",

      path: "",
      server_name: "",

      latest_result: {
        ...latest,

        http_status: null,
      },
    });

    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockResolvedValue(emptyHistory);

    renderDetail();

    await screen.findByRole("heading", {
      name: check.name,
    });

    expect(
      screen.queryByText(
        "HTTP request path",
      ),
    ).toBeNull();

    expect(
      screen.queryByText(
        "TLS verification identity",
      ),
    ).toBeNull();
  });
});

describe("Monitoring detail request lifecycle", () => {
  it("does not request history until the check has been retrieved", async () => {
    let resolveCheck!:
      (value: MonitoringCheckStatus) => void;

    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockReturnValue(
      new Promise((resolve) => {
        resolveCheck = resolve;
      }),
    );

    const history = vi
      .spyOn(
        api,
        "getMonitoringHistory",
      )
      .mockResolvedValue(emptyHistory);

    renderDetail();

    expect(
      screen.getByRole("heading", {
        name: "Loading monitoring check",
      }),
    ).toBeTruthy();

    expect(history).not.toHaveBeenCalled();

    resolveCheck(check);

    await screen.findByText(
      "No retained executions",
    );

    expect(history).toHaveBeenCalledOnce();
  });

  it("does not retrieve history using cached configuration alone", async () => {
    let resolveCheck!:
      (value: MonitoringCheckStatus) => void;

    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockReturnValue(
      new Promise((resolve) => {
        resolveCheck = resolve;
      }),
    );

    const history = vi
      .spyOn(
        api,
        "getMonitoringHistory",
      )
      .mockResolvedValue(emptyHistory);

    renderDetail(
      `/monitoring/${checkID}`,
      check,
    );

    expect(
      screen.getByRole("heading", {
        name: "Waiting for check information",
      }),
    ).toBeTruthy();

    expect(history).not.toHaveBeenCalled();

    resolveCheck(check);

    await screen.findByText(
      "No retained executions",
    );

    expect(history).toHaveBeenCalledOnce();
  });

  it("suppresses cached configuration after a not-found response", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockRejectedValue(
      notFoundError(),
    );

    const history = vi.spyOn(
      api,
      "getMonitoringHistory",
    );

    renderDetail(
      `/monitoring/${checkID}`,
      check,
    );

    await screen.findByRole("heading", {
      name: "Monitoring check not found",
    });

    expect(
      screen.queryByRole("heading", {
        name: check.name,
      }),
    ).toBeNull();

    expect(history).not.toHaveBeenCalled();
  });

  it("displays last known information after a failed check refresh", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    )
      .mockResolvedValueOnce(check)
      .mockRejectedValueOnce(
        new APIError(
          "network",
          "Management request failed",
        ),
      );

    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockResolvedValue(emptyHistory);

    renderDetail();

    await screen.findByText(
      "No retained executions",
    );

    fireEvent.click(
      screen.getByRole("button", {
        name: "Refresh check",
      }),
    );

    expect(
      await screen.findByText(
        /Showing last known information/,
      ),
    ).toBeTruthy();

    expect(
      screen.getByRole("heading", {
        name: check.name,
      }),
    ).toBeTruthy();
  });
});

describe("Monitoring execution history", () => {
  it("loads additional pages with their original cursor", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue(check);

    const history = vi
      .spyOn(
        api,
        "getMonitoringHistory",
      )
      .mockResolvedValueOnce(firstPage)
      .mockResolvedValueOnce(secondPage);

    renderDetail();

    fireEvent.click(
      await screen.findByRole("button", {
        name: "Load more executions",
      }),
    );

    expect(
      await screen.findByText(
        older.sequence,
      ),
    ).toBeTruthy();

    expect(
      historySection().getByText(
        "Other revision",
      ),
    ).toBeTruthy();

    expect(
      historySection().getByText(
        "51 retained executions loaded",
      ),
    ).toBeTruthy();

    expect(
      historySection().getByText(
        "End of retained history",
      ),
    ).toBeTruthy();

    expect(history).toHaveBeenNthCalledWith(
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
  });

  it("preserves existing history when loading another page fails", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue(check);

    vi.spyOn(
      api,
      "getMonitoringHistory",
    )
      .mockResolvedValueOnce(firstPage)
      .mockRejectedValueOnce(
        new APIError(
          "network",
          "Management request failed",
        ),
      );

    renderDetail();

    fireEvent.click(
      await screen.findByRole("button", {
        name: "Load more executions",
      }),
    );

    expect(
      await screen.findByRole("button", {
        name: "Retry loading more",
      }),
    ).toBeTruthy();

    expect(
      historySection().getByText(
        "50 retained executions loaded",
      ),
    ).toBeTruthy();

    expect(
      historySection().getByText(
        /Showing last known information/,
      ),
    ).toBeTruthy();
  });

  it("refreshes history independently of check status", async () => {
    const detail = vi
      .spyOn(
        api,
        "getMonitoringCheck",
      )
      .mockResolvedValue(check);

    const history = vi
      .spyOn(
        api,
        "getMonitoringHistory",
      )
      .mockResolvedValueOnce(emptyHistory)
      .mockResolvedValueOnce({
        results: [latest],

        next_cursor: null,
      });

    renderDetail();

    await screen.findByText(
      "No retained executions",
    );

    fireEvent.click(
      screen.getByRole("button", {
        name: "Refresh history",
      }),
    );

    await waitFor(() => {
      expect(
        historySection().getByText(
          "1 retained executions loaded",
        ),
      ).toBeTruthy();
    });

    expect(history).toHaveBeenCalledTimes(2);
    expect(detail).toHaveBeenCalledOnce();
  });

  it("suppresses previously cached history after a not-found response", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue(check);

    vi.spyOn(
      api,
      "getMonitoringHistory",
    )
      .mockResolvedValueOnce(firstPage)
      .mockRejectedValueOnce(
        notFoundError(),
      );

    renderDetail();

    fireEvent.click(
      await screen.findByRole("button", {
        name: "Load more executions",
      }),
    );

    await screen.findByRole("heading", {
      name: "Execution history unavailable",
    });

    expect(
      historySection().queryByRole(
        "table",
      ),
    ).toBeNull();

    expect(
      historySection().queryByRole(
        "button",
        {
          name: "Load more executions",
        },
      ),
    ).toBeNull();
  });
});

describe("Monitoring administrative lifecycle", () => {
  const disabledCheck:
    MonitoringCheckStatus = {
      ...check,

      enabled: false,

      state: "disabled",

      latest_result: null,
    };

  const newlyEnabled:
    MonitoringCheckStatus = {
      ...disabledCheck,

      revision: "4",

      enabled: true,

      state: "unknown",

      updated_at:
        "2026-11-30T12:10:00Z",
    };

  const newlyDisabled:
    MonitoringCheckStatus = {
      ...disabledCheck,

      revision: "4",

      updated_at:
        "2026-11-30T12:10:00Z",
    };

  function mockHistory(): void {
    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockResolvedValue(
      emptyHistory,
    );
  }

  function mockCollection(
    record: MonitoringCheckStatus,
  ) {
    return vi
      .spyOn(
        api,
        "listMonitoringChecks",
      )
      .mockResolvedValue({
        checks: [record],

        total: 1,
      });
  }

  async function readyButton(
    name: string,
  ): Promise<HTMLButtonElement> {
    const button =
      await screen.findByRole(
        "button",
        { name },
      ) as HTMLButtonElement;

    await waitFor(() => {
      expect(
        button.disabled,
      ).toBe(false);
    });

    return button;
  }

  it("requires confirmation before enabling a check", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    )
      .mockResolvedValueOnce(
        disabledCheck,
      )
      .mockResolvedValue(
        newlyEnabled,
      );

    mockHistory();
    mockCollection(newlyEnabled);

    const enable = vi
      .spyOn(
        api,
        "enableMonitoringCheck",
      )
      .mockResolvedValue(
        newlyEnabled,
      );

    renderDetail();

    fireEvent.click(
      await readyButton(
        "Enable check",
      ),
    );

    expect(
      enable,
    ).not.toHaveBeenCalled();

    fireEvent.click(
      await readyButton(
        "Confirm enablement",
      ),
    );

    await screen.findByText(
      "Enable operation committed.",
    );

    await readyButton(
      "Disable check",
    );

    expect(enable).toHaveBeenCalledWith(
      checkID,

      "3",

      {
        signal:
          expect.any(AbortSignal),
      },
    );

    expect(
      enable,
    ).toHaveBeenCalledOnce();

    expect(
      within(
        screen.getByRole(
          "region",

          {
            name: "Current health",
          },
        ),
      ).getByText("Unknown"),
    ).toBeTruthy();
  });

  it("disables a check without deleting its retained history", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    )
      .mockResolvedValueOnce(check)
      .mockResolvedValue(
        newlyDisabled,
      );

    vi.spyOn(
      api,
      "getMonitoringHistory",
    ).mockResolvedValue({
      results: [latest],

      next_cursor: null,
    });

    mockCollection(newlyDisabled);

    const disable = vi
      .spyOn(
        api,
        "disableMonitoringCheck",
      )
      .mockResolvedValue(
        newlyDisabled,
      );

    renderDetail();

    await screen.findByRole(
      "table",
      {
        name:
          "Monitoring execution history",
      },
    );

    fireEvent.click(
      await readyButton(
        "Disable check",
      ),
    );

    expect(
      disable,
    ).not.toHaveBeenCalled();

    fireEvent.click(
      await readyButton(
        "Confirm disablement",
      ),
    );

    await screen.findByText(
      "Disable operation committed.",
    );

    await readyButton(
      "Enable check",
    );

    expect(
      disable,
    ).toHaveBeenCalledWith(
      checkID,

      "3",

      {
        signal:
          expect.any(AbortSignal),
      },
    );

    expect(
      disable,
    ).toHaveBeenCalledOnce();

    expect(
      historySection().getByText(
        latest.sequence,
      ),
    ).toBeTruthy();

    expect(
      historySection().getByText(
        "Other revision",
      ),
    ).toBeTruthy();
  });

  it("cancels confirmation without submitting an operation", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue(check);

    mockHistory();

    const remove = vi.spyOn(
      api,
      "deleteMonitoringCheck",
    );

    renderDetail();

    fireEvent.click(
      await readyButton(
        "Delete check",
      ),
    );

    expect(
      screen.getByText(
        /This operation cannot be undone/,
      ),
    ).toBeTruthy();

    fireEvent.click(
      screen.getByRole(
        "button",
        { name: "Cancel" },
      ),
    );

    expect(
      screen.queryByRole(
        "button",

        {
          name: "Confirm deletion",
        },
      ),
    ).toBeNull();

    expect(
      remove,
    ).not.toHaveBeenCalled();
  });

  it("invalidates confirmation when the reviewed revision changes", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    )
      .mockResolvedValueOnce(check)
      .mockResolvedValue({
        ...check,

        revision: "4",

        interval_seconds: 120,

        latest_result: null,

        state: "unknown",
      });

    mockHistory();

    const remove = vi.spyOn(
      api,
      "deleteMonitoringCheck",
    );

    renderDetail();

    fireEvent.click(
      await readyButton(
        "Delete check",
      ),
    );

    expect(
      screen.getByRole(
        "button",

        {
          name: "Confirm deletion",
        },
      ),
    ).toBeTruthy();

    fireEvent.click(
      screen.getByRole(
        "button",

        {
          name: "Refresh check",
        },
      ),
    );

    await screen.findByText(
      /has changed since confirmation was requested/,
    );

    expect(
      screen.queryByRole(
        "button",

        {
          name: "Confirm deletion",
        },
      ),
    ).toBeNull();

    expect(
      remove,
    ).not.toHaveBeenCalled();
  });

  it("prevents confirmation after a failed detail refresh", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    )
      .mockResolvedValueOnce(check)
      .mockRejectedValue(
        new APIError(
          "network",

          "Management request failed",
        ),
      );

    mockHistory();

    const disable = vi.spyOn(
      api,
      "disableMonitoringCheck",
    );

    renderDetail();

    fireEvent.click(
      await readyButton(
        "Disable check",
      ),
    );

    fireEvent.click(
      screen.getByRole(
        "button",

        {
          name: "Refresh check",
        },
      ),
    );

    await screen.findByText(
      /Showing last known information/,
    );

    const confirmation =
      screen.getByRole(
        "button",

        {
          name: "Confirm disablement",
        },
      ) as HTMLButtonElement;

    expect(
      confirmation.disabled,
    ).toBe(true);

    fireEvent.click(confirmation);

    expect(
      disable,
    ).not.toHaveBeenCalled();
  });

  it("requires a new decision after a revision conflict", async () => {
    const concurrent:
      MonitoringCheckStatus = {
        ...check,

        revision: "4",

        interval_seconds: 120,

        state: "unknown",

        latest_result: null,
      };

    vi.spyOn(
      api,
      "getMonitoringCheck",
    )
      .mockResolvedValueOnce(check)
      .mockResolvedValue(
        concurrent,
      );

    mockHistory();
    mockCollection(concurrent);

    const disable = vi
      .spyOn(
        api,
        "disableMonitoringCheck",
      )
      .mockRejectedValue(
        new APIError(
          "http",

          "Management request failed",

          409,
        ),
      );

    renderDetail();

    fireEvent.click(
      await readyButton(
        "Disable check",
      ),
    );

    fireEvent.click(
      await readyButton(
        "Confirm disablement",
      ),
    );

    await screen.findByText(
      "Disable operation could not be confirmed.",
    );

    await readyButton(
      "Disable check",
    );

    expect(
      screen.queryByRole(
        "button",

        {
          name: "Confirm disablement",
        },
      ),
    ).toBeNull();

    expect(
      disable,
    ).toHaveBeenCalledOnce();

    // Recovery never automatically
    // resubmits the operation.
    fireEvent.click(
      await readyButton(
        "Disable check",
      ),
    );

    expect(
      within(
        screen.getByRole(
          "region",

          {
            name:
              "Confirm disablement",
          },
        ),
      ).getByText("4"),
    ).toBeTruthy();

    expect(
      disable,
    ).toHaveBeenCalledOnce();
  });


it("deletes a check and returns to the monitoring collection", async () => {
  let deleted = false;

  vi.spyOn(
    api,
    "getMonitoringCheck",
  ).mockImplementation(async () => {
    if (deleted) {
      throw notFoundError();
    }

    return check;
  });

  vi.spyOn(
    api,
    "listMonitoringChecks",
  ).mockImplementation(async () => {
    return deleted
      ? {
          checks: [],
          total: 0,
        }
      : {
          checks: [check],
          total: 1,
        };
  });

  vi.spyOn(
    api,
    "getMonitoringHistory",
  ).mockImplementation(async () => {
    if (deleted) {
      throw notFoundError();
    }

    return {
      results: [latest],

      next_cursor: null,
    };
  });

  const remove = vi
    .spyOn(
      api,
      "deleteMonitoringCheck",
    )
    .mockImplementation(async () => {
      deleted = true;
    });

  const { client } =
    renderDetail();

  await screen.findByRole(
    "table",

    {
      name:
        "Monitoring execution history",
    },
  );

  fireEvent.click(
    await readyButton(
      "Delete check",
    ),
  );

  fireEvent.click(
    await readyButton(
      "Confirm deletion",
    ),
  );

  await screen.findByRole(
    "heading",

    {
      name: "Monitoring",
    },
  );

  expect(
    await screen.findByText(
      "No configured health checks",
    ),
  ).toBeTruthy();

  expect(
    screen.getByText(
      "Deletion committed.",
    ),
  ).toBeTruthy();

  expect(
    remove,
  ).toHaveBeenCalledWith(
    checkID,

    "3",

    {
      signal:
        expect.any(AbortSignal),
    },
  );

  expect(
    remove,
  ).toHaveBeenCalledOnce();

  await waitFor(() => {
    expect(
      client.getQueryData(
        monitoringKeys.history(
          checkID,
        ),
      ),
    ).toBeUndefined();

    expect(
      client.getQueryState(
        monitoringKeys.history(
          checkID,
        ),
      ),
    ).toBeUndefined();
  });
});

  it("does not redirect after leaving the detail page during deletion", async () => {
    let resolveDeletion!:
      () => void;

    const remove = vi
      .spyOn(
        api,
        "deleteMonitoringCheck",
      )
      .mockReturnValue(
        new Promise<void>(
          (resolve) => {
            resolveDeletion =
              resolve;
          },
        ),
      );

    vi.spyOn(
      api,
      "getMonitoringCheck",
    )
      .mockResolvedValueOnce(check)
      .mockRejectedValue(
        notFoundError(),
      );

    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue({
      checks: [],

      total: 0,
    });

    mockHistory();

    renderDetail();

    fireEvent.click(
      await readyButton(
        "Delete check",
      ),
    );

    fireEvent.click(
      await readyButton(
        "Confirm deletion",
      ),
    );

    await waitFor(() => {
      expect(
        remove,
      ).toHaveBeenCalledOnce();
    });

    fireEvent.click(
      screen.getByRole(
        "link",

        {
          name:
            "Back to monitoring",
        },
      ),
    );

    await screen.findByRole(
      "heading",

      {
        name: "Monitoring",
      },
    );

    await act(async () => {
      resolveDeletion();
    });

    await screen.findByText(
      "Deletion committed.",
    );

    expect(
      screen.getByRole(
        "heading",

        {
          name: "Monitoring",
        },
      ),
    ).toBeTruthy();
  });
});
