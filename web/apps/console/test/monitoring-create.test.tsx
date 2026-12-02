
// @vitest-environment jsdom

import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";

import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";

import {
  MemoryRouter,
  Route,
  Routes,
  useParams,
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
  MonitoringMutationProvider,
} from "../src/features/monitoring/MonitoringMutationProvider";

import {
  MonitoringLayout,
} from "../src/layouts/MonitoringLayout";

import {
  MonitoringPage,
} from "../src/pages/MonitoringPage";

import {
  MonitoringCreatePage,
} from "../src/pages/MonitoringCreatePage";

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

const created: MonitoringCheckStatus = {
  ...config,

  id: checkID,
  revision: "1",

  enabled: false,
  state: "disabled",

  created_at:
    "2026-11-30T12:00:00Z",

  updated_at:
    "2026-11-30T12:00:00Z",

  latest_result: null,
};

const clients: QueryClient[] = [];

function DetailProbe() {
  const { checkId } =
    useParams();

  return (
    <h1>
      Created check {checkId}
    </h1>
  );
}

function renderCreation() {
  const client =
    new QueryClient({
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

  return render(
    <QueryClientProvider client={client}>
      <MonitoringMutationProvider>
        <MemoryRouter
          initialEntries={[
            "/monitoring/new",
          ]}
        >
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
                path="new"
                element={<MonitoringCreatePage />}
              />

              <Route
                path=":checkId"
                element={<DetailProbe />}
              />
            </Route>
          </Routes>
        </MemoryRouter>
      </MonitoringMutationProvider>
    </QueryClientProvider>,
  );
}

function change(
  label: string,
  value: string,
): void {
  fireEvent.change(
    screen.getByLabelText(label),

    {
      target: {
        value,
      },
    },
  );
}

function fillHTTPSConfiguration(): void {
  change(
    "Check name",
    config.name,
  );

  change(
    "Protocol",
    config.type,
  );

  change(
    "Target address",
    config.address,
  );

  change(
    "Target port",
    String(config.port),
  );

  change(
    "HTTP request path",
    config.path,
  );

  change(
    "TLS server name",
    config.server_name,
  );
}

function submitCreation(): void {
  fireEvent.click(
    screen.getByRole("button", {
      name: "Create check",
    }),
  );
}

function mockCreatedState() {
  vi.spyOn(
    api,
    "listMonitoringChecks",
  ).mockResolvedValue({
    checks: [created],

    total: 1,
  });

  vi.spyOn(
    api,
    "getMonitoringCheck",
  ).mockResolvedValue(created);
}

afterEach(() => {
  cleanup();

  for (const client of clients) {
    client.clear();
  }

  clients.length = 0;

  onlineManager.setOnline(true);

  vi.restoreAllMocks();
});

describe("Monitoring creation form", () => {
  it("initializes a disabled-by-default TCP creation workflow", () => {
    renderCreation();

    expect(
      screen.getByRole("heading", {
        name: "Create monitoring check",
      }),
    ).toBeTruthy();

    expect(
      screen.getByText(
        "New checks are created disabled.",
      ),
    ).toBeTruthy();

    expect(
      (
        screen.getByLabelText(
          "Protocol",
        ) as HTMLSelectElement
      ).value,
    ).toBe("tcp");

    expect(
      screen.queryByLabelText(
        "HTTP request path",
      ),
    ).toBeNull();

    expect(
      screen.queryByLabelText(
        "TLS server name",
      ),
    ).toBeNull();

    expect(
      screen.queryByRole("checkbox"),
    ).toBeNull();
  });

  it("displays protocol-specific configuration fields", () => {
    renderCreation();

    change("Protocol", "http");

    expect(
      screen.getByLabelText(
        "HTTP request path",
      ),
    ).toBeTruthy();

    expect(
      screen.queryByLabelText(
        "TLS server name",
      ),
    ).toBeNull();

    change("Protocol", "https");

    expect(
      screen.getByLabelText(
        "TLS server name",
      ),
    ).toBeTruthy();

    change("Protocol", "tcp");

    expect(
      screen.queryByLabelText(
        "HTTP request path",
      ),
    ).toBeNull();

    expect(
      screen.queryByLabelText(
        "TLS server name",
      ),
    ).toBeNull();
  });

  it("rejects invalid configurations before submitting", () => {
    const request = vi.spyOn(
      api,
      "createMonitoringCheck",
    );

    renderCreation();

    change(
      "Check name",
      "Invalid target",
    );

    change(
      "Target address",
      "8.8.8.8",
    );

    change(
      "Target port",
      "65536",
    );

    submitCreation();

    expect(
      screen.getByText(
        "Invalid monitoring configuration",
      ),
    ).toBeTruthy();

    expect(
      screen.getByText(
        /Target address must be/,
      ),
    ).toBeTruthy();

    expect(
      screen.getByText(
        /Target port must be/,
      ),
    ).toBeTruthy();

    expect(
      request,
    ).not.toHaveBeenCalled();
  });

  it("submits a validated configuration and navigates to the created check", async () => {
    const request = vi
      .spyOn(
        api,
        "createMonitoringCheck",
      )
      .mockResolvedValue(created);

    mockCreatedState();

    renderCreation();

    fillHTTPSConfiguration();

    submitCreation();

    expect(
      await screen.findByRole(
        "heading",

        {
          name:
            `Created check ${checkID}`,
        },
      ),
    ).toBeTruthy();

    expect(
      request,
    ).toHaveBeenCalledWith(
      config,

      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(request).toHaveBeenCalledOnce();

    expect(
      screen.getByText(
        "Creation committed.",
      ),
    ).toBeTruthy();
  });

  it("does not transmit hidden HTTP or TLS fields after changing protocol", async () => {
    const tcpConfig: MonitoringCheckConfig = {
      ...config,

      type: "tcp",

      path: "",
      server_name: "",
    };

    const tcpCheck: MonitoringCheckStatus = {
      ...created,
      ...tcpConfig,
    };

    const request = vi
      .spyOn(
        api,
        "createMonitoringCheck",
      )
      .mockResolvedValue(tcpCheck);

    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue({
      checks: [tcpCheck],

      total: 1,
    });

    vi.spyOn(
      api,
      "getMonitoringCheck",
    ).mockResolvedValue(tcpCheck);

    renderCreation();

    fillHTTPSConfiguration();

    change("Protocol", "tcp");

    submitCreation();

    await screen.findByRole(
      "heading",

      {
        name:
          `Created check ${checkID}`,
      },
    );

    expect(request).toHaveBeenCalledWith(
      tcpConfig,

      {
        signal: expect.any(AbortSignal),
      },
    );
  });
});

describe("Monitoring creation recovery", () => {
  it("preserves the draft following a confirmed rejection", async () => {
    const request = vi
      .spyOn(
        api,
        "createMonitoringCheck",
      )
      .mockRejectedValue(
        new APIError(
          "http",
          "Management request failed",
          409,
        ),
      );

    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue({
      checks: [],

      total: 0,
    });

    renderCreation();

    fillHTTPSConfiguration();

    submitCreation();

    await screen.findByText(
      /monitoring configuration limit/,
    );

    await waitFor(() => {
      expect(
        (
          screen.getByRole(
            "button",
            {
              name: "Create check",
            },
          ) as HTMLButtonElement
        ).disabled,
      ).toBe(false);
    });

    expect(
      (
        screen.getByLabelText(
          "Check name",
        ) as HTMLInputElement
      ).value,
    ).toBe(config.name);

    expect(request).toHaveBeenCalledOnce();
  });

  it("requires collection review after uncertain creation", async () => {
    const request = vi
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

    mockCreatedState();

    renderCreation();

    fillHTTPSConfiguration();

    submitCreation();

    await screen.findByText(
      /A check may have been created/,
    );

    await waitFor(() => {
      expect(
        (
          screen.getByRole(
            "button",
            {
              name: "Create check",
            },
          ) as HTMLButtonElement
        ).disabled,
      ).toBe(true);
    });

    fireEvent.click(
      screen.getByRole("link", {
        name: "Review monitoring checks",
      }),
    );

    await screen.findByRole("link", {
      name: config.name,
    });

    fireEvent.click(
      await screen.findByRole(
        "button",

        {
          name: "I reviewed the checks",
        },
      ),
    );

    fireEvent.click(
      screen.getByRole("link", {
        name: "Create check",
      }),
    );

    expect(
      (
        screen.getByRole("button", {
          name: "Create check",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(false);

    // No automatic creation replay occurred.
    expect(request).toHaveBeenCalledOnce();
  });

  it("blocks additional changes when authoritative recovery fails", async () => {
    const request = vi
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
      .mockRejectedValue(
        new APIError(
          "network",
          "Management request failed",
        ),
      );

    renderCreation();

    fillHTTPSConfiguration();

    submitCreation();

    await screen.findByText(
      "Authoritative refresh required",
    );

    expect(
      (
        screen.getByRole("button", {
          name: "Create check",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);

    list.mockResolvedValue({
      checks: [created],

      total: 1,
    });

    fireEvent.click(
      screen.getByRole("button", {
        name: "Refresh monitoring state",
      }),
    );

    await waitFor(() => {
      expect(
        screen.queryByText(
          "Authoritative refresh required",
        ),
      ).toBeNull();
    });

    // Even after recovery succeeds, an uncertain
    // creation still requires collection review.
    expect(
      (
        screen.getByRole("button", {
          name: "Create check",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);

    expect(request).toHaveBeenCalledOnce();
  });

  it("does not submit offline creation requests", async () => {
    onlineManager.setOnline(false);

    const request = vi.spyOn(
      api,
      "createMonitoringCheck",
    );

    renderCreation();

    fillHTTPSConfiguration();

    submitCreation();

    expect(
      await screen.findByText(
        /No monitoring operation was submitted/,
      ),
    ).toBeTruthy();

    expect(
      request,
    ).not.toHaveBeenCalled();

    await act(async () => {
      onlineManager.setOnline(true);
    });

    expect(
      request,
    ).not.toHaveBeenCalled();
  });

  it("does not redirect after the administrator leaves the creation page", async () => {
    let resolveCreation!:
      (value: MonitoringCheckStatus) => void;

    const request = vi
      .spyOn(
        api,
        "createMonitoringCheck",
      )
      .mockReturnValue(
        new Promise((resolve) => {
          resolveCreation = resolve;
        }),
      );

    mockCreatedState();

    renderCreation();

    fillHTTPSConfiguration();

    submitCreation();

    await waitFor(() => {
      expect(request).toHaveBeenCalledOnce();
    });

    fireEvent.click(
      screen.getByRole("link", {
        name: "Back to monitoring",
      }),
    );

    await screen.findByRole("heading", {
      name: "Monitoring",
    });

    await act(async () => {
      resolveCreation(created);
    });

    await screen.findByText(
      "Creation committed.",
    );

    expect(
      screen.getByRole("heading", {
        name: "Monitoring",
      }),
    ).toBeTruthy();

    expect(
      screen.queryByRole("heading", {
        name:
          `Created check ${checkID}`,
      }),
    ).toBeNull();
  });
});

describe("Monitoring collection review security", () => {
  it("requires the complete unfiltered collection to be reviewed", async () => {
    const request = vi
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

    mockCreatedState();

    renderCreation();

    fillHTTPSConfiguration();

    submitCreation();

    fireEvent.click(
      await screen.findByRole(
        "link",

        {
          name:
            "Review monitoring checks",
        },
      ),
    );

    await screen.findByRole(
      "link",

      {
        name: config.name,
      },
    );

    const acknowledge =
      await screen.findByRole(
        "button",

        {
          name:
            "I reviewed the checks",
        },
      ) as HTMLButtonElement;

    await waitFor(() => {
      expect(
        acknowledge.disabled,
      ).toBe(false);
    });

    change(
      "Search checks",
      "does not exist",
    );

    expect(
      acknowledge.disabled,
    ).toBe(true);

    expect(
      screen.getByText(
        /Clear all search and health filters/,
      ),
    ).toBeTruthy();

    fireEvent.click(
      screen.getByRole(
        "button",

        {
          name: "Clear filters",
        },
      ),
    );

    expect(
      acknowledge.disabled,
    ).toBe(false);

    change(
      "Health state",
      "healthy",
    );

    expect(
      acknowledge.disabled,
    ).toBe(true);

    fireEvent.click(
      screen.getByRole(
        "button",

        {
          name: "Clear filters",
        },
      ),
    );

    expect(
      acknowledge.disabled,
    ).toBe(false);

    fireEvent.click(
      acknowledge,
    );

    expect(
      screen.queryByText(
        "Creation outcome requires review",
      ),
    ).toBeNull();

    expect(
      request,
    ).toHaveBeenCalledOnce();
  });

  it("rejects collection acknowledgment after a failed refresh", async () => {
    vi.spyOn(
      api,
      "createMonitoringCheck",
    ).mockRejectedValue(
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
      .mockResolvedValue({
        checks: [created],

        total: 1,
      });

    renderCreation();

    fillHTTPSConfiguration();

    submitCreation();

    fireEvent.click(
      await screen.findByRole(
        "link",

        {
          name:
            "Review monitoring checks",
        },
      ),
    );

    await screen.findByRole(
      "link",

      {
        name: config.name,
      },
    );

    const acknowledge =
      await screen.findByRole(
        "button",

        {
          name:
            "I reviewed the checks",
        },
      ) as HTMLButtonElement;

    await waitFor(() => {
      expect(
        acknowledge.disabled,
      ).toBe(false);
    });

    list.mockRejectedValue(
      new APIError(
        "network",
        "Management request failed",
      ),
    );

    fireEvent.click(
      screen.getByRole(
        "button",

        {
          name: "Refresh",
        },
      ),
    );

    await screen.findByText(
      /Showing last known information/,
    );

    expect(
      acknowledge.disabled,
    ).toBe(true);

    expect(
      screen.getByRole(
        "link",

        {
          name: config.name,
        },
      ),
    ).toBeTruthy();

    list.mockResolvedValue({
      checks: [created],

      total: 1,
    });

    fireEvent.click(
      screen.getByRole(
        "button",

        {
          name: "Refresh",
        },
      ),
    );

    await waitFor(() => {
      expect(
        acknowledge.disabled,
      ).toBe(false);
    });

    fireEvent.click(
      acknowledge,
    );

    expect(
      screen.queryByText(
        "Creation outcome requires review",
      ),
    ).toBeNull();
  });
});
