
// @vitest-environment jsdom

import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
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
  type MonitoringCheckConfig,
  type MonitoringCheckStatus,
} from "@rackos/api-client";

import { api } from "../src/app/services";

import {
  monitoringKeys,
} from "../src/hooks/useMonitoring";

import {
  MonitoringMutationProvider,
} from "../src/features/monitoring/MonitoringMutationProvider";

import {
  MonitoringLayout,
} from "../src/layouts/MonitoringLayout";

import {
  MonitoringEditPage,
} from "../src/pages/MonitoringEditPage";

const checkID =
  "00000000-0000-4000-8000-000000000001";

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

const original: MonitoringCheckStatus = {
  ...config,

  id: checkID,

  revision: "3",

  enabled: true,
  state: "unknown",

  created_at:
    "2026-11-30T12:00:00Z",

  updated_at:
    "2026-11-30T12:05:00Z",

  latest_result: null,
};

const updated: MonitoringCheckStatus = {
  ...original,

  revision: "4",

  interval_seconds: 120,

  updated_at:
    "2026-11-30T12:10:00Z",
};

const concurrent: MonitoringCheckStatus = {
  ...original,

  revision: "4",

  name: "Updated by another session",

  interval_seconds: 300,

  updated_at:
    "2026-11-30T12:10:00Z",
};

const clients: QueryClient[] = [];

function renderEditor(
  id = checkID,
  cached?: MonitoringCheckStatus,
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

  if (cached !== undefined) {
    client.setQueryData(
      monitoringKeys.detail(cached.id),

      cached,
    );
  }

  return render(
    <QueryClientProvider client={client}>
      <MonitoringMutationProvider>
        <MemoryRouter
          initialEntries={[
            `/monitoring/${id}/edit`,
          ]}
        >
          <Routes>
            <Route
              path="/monitoring"
              element={<MonitoringLayout />}
            >
              <Route
                path=":checkId/edit"
                element={<MonitoringEditPage />}
              />

              <Route
                path=":checkId"
                element={
                  <h1>
                    Check details
                  </h1>
                }
              />
            </Route>
          </Routes>
        </MemoryRouter>
      </MonitoringMutationProvider>
    </QueryClientProvider>,
  );
}

async function waitForForm() {
  await screen.findByLabelText(
    "Check name",
  );
}

function fieldValue(
  label: string,
): string {
  return (
    screen.getByLabelText(label) as
      HTMLInputElement
  ).value;
}

function change(
  label: string,
  value: string,
): void {
  fireEvent.change(
    screen.getByLabelText(label),

    {
      target: { value },
    },
  );
}

function saveButton():
  HTMLButtonElement {
  return screen.getByRole(
    "button",

    {
      name: "Save configuration",
    },
  ) as HTMLButtonElement;
}

function refreshConfiguration(): void {
  fireEvent.click(
    screen.getByRole("button", {
      name: "Refresh configuration",
    }),
  );
}

function mockCollection(
  check: MonitoringCheckStatus,
) {
  return vi
    .spyOn(
      api,
      "listMonitoringChecks",
    )
    .mockResolvedValue({
      checks: [check],

      total: 1,
    });
}

afterEach(() => {
  cleanup();

  for (const client of clients) {
    client.clear();
  }

  clients.length = 0;

  vi.restoreAllMocks();
});

describe("Monitoring configuration editing", () => {
  it("rejects malformed check identities", () => {
    const request = vi.spyOn(
      api,
      "getMonitoringCheck",
    );

    renderEditor("invalid");

    expect(
      screen.getByRole("heading", {
        name: "Invalid monitoring check ID",
      }),
    ).toBeTruthy();

    expect(
      request,
    ).not.toHaveBeenCalled();
  });

  it("initializes fields from authoritative configuration", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue(original);

    renderEditor();

    await waitForForm();

    expect(
      fieldValue("Check name"),
    ).toBe(config.name);

    expect(
      fieldValue("Target address"),
    ).toBe(config.address);

    expect(
      fieldValue("Target port"),
    ).toBe("443");

    expect(
      fieldValue("HTTP request path"),
    ).toBe("/health");

    expect(
      fieldValue("TLS server name"),
    ).toBe("nas.home.arpa");

    expect(
      fieldValue(
        "Execution interval (seconds)",
      ),
    ).toBe("60");

    expect(saveButton().disabled).toBe(false);
  });

  it("does not initialize an editable draft using cached data alone", () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockReturnValue(
      new Promise<
        MonitoringCheckStatus
      >(() => {
        // Await authoritative response.
      }),
    );

    renderEditor(
      checkID,
      original,
    );

    expect(
      screen.getByRole("heading", {
        name: "Loading monitoring configuration",
      }),
    ).toBeTruthy();

    expect(
      screen.queryByLabelText(
        "Check name",
      ),
    ).toBeNull();
  });

  it("submits the reviewed revision and complete configuration", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    )
      .mockResolvedValueOnce(original)
      .mockResolvedValue(updated);

    mockCollection(updated);

    const request = vi
      .spyOn(
        api,
        "updateMonitoringCheck",
      )
      .mockResolvedValue(updated);

    renderEditor();

    await waitForForm();

    change(
      "Execution interval (seconds)",
      "120",
    );

    fireEvent.click(saveButton());

    await screen.findByRole("heading", {
      name: "Check details",
    });

    expect(request).toHaveBeenCalledWith(
      checkID,

      {
        ...config,

        interval_seconds: 120,

        expected_revision: "3",
      },

      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(request).toHaveBeenCalledOnce();

    expect(
      screen.getByText(
        "Configuration update committed.",
      ),
    ).toBeTruthy();
  });

  it("preserves unsaved edits during a same-revision refresh", async () => {
    const detail = vi
      .spyOn(
        api,
        "getMonitoringCheck",
      )
      .mockResolvedValue(original);

    renderEditor();

    await waitForForm();

    change(
      "Execution interval (seconds)",
      "120",
    );

    refreshConfiguration();

    await waitFor(() => {
      expect(detail).toHaveBeenCalledTimes(2);

      expect(
        saveButton().disabled,
      ).toBe(false);
    });

    expect(
      fieldValue(
        "Execution interval (seconds)",
      ),
    ).toBe("120");
  });

  it("blocks outdated drafts when the configuration revision changes", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    )
      .mockResolvedValueOnce(original)
      .mockResolvedValue(concurrent);

    const request = vi.spyOn(
      api,
      "updateMonitoringCheck",
    );

    renderEditor();

    await waitForForm();

    change(
      "Execution interval (seconds)",
      "120",
    );

    refreshConfiguration();

    await screen.findByText(
      "Configuration changed on the appliance",
    );

    expect(
      fieldValue(
        "Execution interval (seconds)",
      ),
    ).toBe("120");

    expect(
      saveButton().disabled,
    ).toBe(true);

    fireEvent.click(saveButton());

    expect(
      request,
    ).not.toHaveBeenCalled();

    fireEvent.click(
      screen.getByRole("button", {
        name:
          "Discard draft and load current configuration",
      }),
    );

    expect(
      fieldValue("Check name"),
    ).toBe(concurrent.name);

    expect(
      fieldValue(
        "Execution interval (seconds)",
      ),
    ).toBe("300");

    expect(
      saveButton().disabled,
    ).toBe(false);
  });

  it("preserves a conflicting draft and requires explicit review", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    )
      .mockResolvedValueOnce(original)
      .mockResolvedValue(concurrent);

    mockCollection(concurrent);

    const request = vi
      .spyOn(
        api,
        "updateMonitoringCheck",
      )
      .mockRejectedValue(
        new APIError(
          "http",

          "Management request failed",

          409,
        ),
      );

    renderEditor();

    await waitForForm();

    change(
      "Execution interval (seconds)",
      "120",
    );

    fireEvent.click(saveButton());

    await screen.findByText(
      "Configuration changed on the appliance",
    );

    expect(
      fieldValue(
        "Execution interval (seconds)",
      ),
    ).toBe("120");

    expect(
      saveButton().disabled,
    ).toBe(true);

    expect(request).toHaveBeenCalledOnce();

    await waitFor(() => {
      const reload = screen.getByRole(
        "button",

        {
          name:
            "Discard draft and load current configuration",
        },
      ) as HTMLButtonElement;

      expect(reload.disabled).toBe(false);
    });

    fireEvent.click(
      screen.getByRole("button", {
        name:
          "Discard draft and load current configuration",
      }),
    );

    expect(
      fieldValue(
        "Execution interval (seconds)",
      ),
    ).toBe("300");

    expect(request).toHaveBeenCalledOnce();
  });

  it("blocks saving after a failed configuration refresh", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    )
      .mockResolvedValueOnce(original)
      .mockRejectedValue(
        new APIError(
          "network",

          "Management request failed",
        ),
      );

    const request = vi.spyOn(
      api,
      "updateMonitoringCheck",
    );

    renderEditor();

    await waitForForm();

    change(
      "Execution interval (seconds)",
      "120",
    );

    refreshConfiguration();

    await screen.findByText(
      /Showing last known information/,
    );

    expect(
      fieldValue(
        "Execution interval (seconds)",
      ),
    ).toBe("120");

    expect(
      saveButton().disabled,
    ).toBe(true);

    expect(
      request,
    ).not.toHaveBeenCalled();
  });

  it("suppresses editing after the check has been deleted", async () => {
    vi.spyOn(
      api,
      "getMonitoringCheck",
    )
      .mockResolvedValueOnce(original)
      .mockRejectedValue(
        new APIError(
          "http",

          "Management request failed",

          404,
        ),
      );

    renderEditor();

    await waitForForm();

    refreshConfiguration();

    await screen.findByRole("heading", {
      name: "Monitoring check not found",
    });

    expect(
      screen.queryByRole("form", {
        name: "Monitoring configuration",
      }),
    ).toBeNull();
  });
});
