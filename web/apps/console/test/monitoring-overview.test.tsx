
// @vitest-environment jsdom

import {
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
} from "react-router";

import {
  afterEach,
  beforeEach,
  describe,
  expect,
  it,
  vi,
} from "vitest";

import {
  APIError,
  type MonitoringCheckStatus,
  type MonitoringListResponse,
  type MonitoringResult,
} from "@rackos/api-client";

import App from "../src/App";

import {
  api,
} from "../src/app/services";

import {
  MonitoringPage,
} from "../src/pages/MonitoringPage";

import {
  MonitoringMutationProvider,
} from "../src/features/monitoring/MonitoringMutationProvider";

const checkID =
  "00000000-0000-4000-8000-000000000001";

const result: MonitoringResult = {
  id:
    "00000000-0000-4000-8000-000000000101",

  check_id: checkID,

  revision: "3",

  sequence: "9007199254740993",

  started_at:
    "2026-11-30T12:05:01Z",

  completed_at:
    "2026-11-30T12:05:01.024Z",

  duration_millis: 24,

  classification: "success",

  http_status: 200,
};

const healthy: MonitoringCheckStatus = {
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

  latest_result: result,
};

const unhealthyID =
  "00000000-0000-4000-8000-000000000002";

const unhealthy: MonitoringCheckStatus = {
  ...healthy,

  id: unhealthyID,

  name: "Backup service",

  type: "tcp",

  address: "192.168.1.20",

  port: 22,

  path: "",

  server_name: "",

  state: "unhealthy",

  latest_result: {
    ...result,

    id:
      "00000000-0000-4000-8000-000000000102",

    check_id: unhealthyID,

    sequence: "9007199254740994",

    classification: "connection_refused",

    http_status: null,
  },
};

const unknownID =
  "00000000-0000-4000-8000-000000000003";

const unknown: MonitoringCheckStatus = {
  ...healthy,

  id: unknownID,

  name: "Switch HTTP",

  type: "http",

  address: "192.168.1.2",

  port: 80,

  path: "/",

  server_name: "",

  state: "unknown",

  latest_result: {
    ...result,

    id:
      "00000000-0000-4000-8000-000000000103",

    check_id: unknownID,

    sequence: "9007199254740995",

    classification: "policy_denied",

    duration_millis: 0,

    http_status: null,
  },
};

const disabled: MonitoringCheckStatus = {
  ...healthy,

  id:
    "00000000-0000-4000-8000-000000000004",

  name: "Disabled service",

  address: "192.168.1.40",

  server_name: "service.home.arpa",

  enabled: false,

  state: "disabled",

  latest_result: null,
};

const collection: MonitoringListResponse = {
  checks: [
    healthy,
    unhealthy,
    unknown,
    disabled,
  ],

  total: 4,
};

const clients: QueryClient[] = [];

function createTestQueryClient() {
  const client = new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,

        gcTime: Infinity,

        refetchOnWindowFocus: false,

        refetchOnReconnect: false,
      },
    },
  });

  clients.push(client);

  return client;
}

function renderOverview() {
  const client =
    createTestQueryClient();

  return render(
    <QueryClientProvider client={client}>
      <MonitoringMutationProvider>
        <MemoryRouter>
          <MonitoringPage />
        </MemoryRouter>
      </MonitoringMutationProvider>
    </QueryClientProvider>,
  );
}

function renderApplication(
  path: string,
) {
  const client =
    createTestQueryClient();

  return render(
    <QueryClientProvider client={client}>
      <MonitoringMutationProvider>
        <MemoryRouter initialEntries={[path]}>
          <App />
        </MemoryRouter>
      </MonitoringMutationProvider>
    </QueryClientProvider>,
  );
}

function monitoringTable() {
  return screen.getByRole(
    "table",
    {
      name:
        "Appliance-native monitoring checks",
    },
  );
}

beforeEach(() => {
  vi.spyOn(
    api,
    "getHealth",
  ).mockResolvedValue({
    status: "healthy",
  });

  vi.spyOn(
    api,
    "getReadiness",
  ).mockResolvedValue({
    status: "ready",
  });

  vi.spyOn(
    api,
    "getVersion",
  ).mockResolvedValue({
    name: "RackOS",

    version: "0.1.0-test",
  });
});

afterEach(() => {
  cleanup();

  for (const client of clients) {
    client.clear();
  }

  clients.length = 0;

  vi.restoreAllMocks();
});

describe("Monitoring overview", () => {
  it("renders the monitoring page and health summary", async () => {
    const request = vi
      .spyOn(
        api,
        "listMonitoringChecks",
      )
      .mockResolvedValue(collection);

    renderOverview();

    expect(
      screen.getByRole(
        "heading",
        { name: "Monitoring" },
      ),
    ).toBeTruthy();

    await screen.findByText(
      healthy.name,
    );

    const summary = within(
      screen.getByRole(
        "region",
        {
          name:
            "Monitoring health summary",
        },
      ),
    );

    expect(
      summary.getByText("4"),
    ).toBeTruthy();

    expect(
      summary.getAllByText("1"),
    ).toHaveLength(4);

    for (const label of [
      "Total checks",
      "Healthy",
      "Unhealthy",
      "Unknown",
      "Disabled",
    ]) {
      expect(
        summary.getByRole(
          "heading",
          { name: label },
        ),
      ).toBeTruthy();
    }

    expect(
      within(
        monitoringTable(),
      ).getAllByRole("row"),
    ).toHaveLength(5);

    expect(request).toHaveBeenCalledWith({
      signal: expect.any(AbortSignal),
    });
  });

  it("displays destinations and execution information", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue(collection);

    renderOverview();

    const row = await screen.findByRole(
      "row",
      { name: /NAS HTTPS/ },
    );

    expect(
      within(row).getByText(
        "192.168.1.10:443/health",
      ),
    ).toBeTruthy();

    expect(
      within(row).getByText(
        "nas.home.arpa",
      ),
    ).toBeTruthy();

    expect(
      within(row).getByText("Success"),
    ).toBeTruthy();

    expect(
      within(row).getByText("HTTP 200"),
    ).toBeTruthy();

    expect(
      within(row).getByText("24 ms"),
    ).toBeTruthy();

    // Only the check name links to the internal
    // monitoring detail page.
    const links =
      within(row).getAllByRole("link");

    expect(links).toHaveLength(1);

    expect(
      links[0]?.getAttribute("href"),
    ).toBe(`/monitoring/${checkID}`);

    expect(
      within(row).getByRole("link", {
        name: healthy.name,
      }),
    ).toBeTruthy();
  });

  it("distinguishes unknown health from execution failure", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue(collection);

    renderOverview();

    const row = await screen.findByRole(
      "row",
      { name: /Switch HTTP/ },
    );

    expect(
      within(row).getByText("Unknown"),
    ).toBeTruthy();

    expect(
      within(row).getByText(
        "Destination policy denied",
      ),
    ).toBeTruthy();

    expect(
      within(row).queryByText("Unhealthy"),
    ).toBeNull();
  });

  it("does not independently calculate health from successful results", async () => {
    const stale: MonitoringCheckStatus = {
      ...healthy,

      state: "unknown",
    };

    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue({
      checks: [stale],

      total: 1,
    });

    renderOverview();

    const row = await screen.findByRole(
      "row",
      { name: /NAS HTTPS/ },
    );

    expect(
      within(row).getByText("Unknown"),
    ).toBeTruthy();

    expect(
      within(row).getByText("Success"),
    ).toBeTruthy();

    expect(
      within(row).queryByText("Healthy"),
    ).toBeNull();
  });

  it("displays disabled checks without inventing an execution result", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue(collection);

    renderOverview();

    const row = await screen.findByRole(
      "row",
      {
        name: /Disabled service/,
      },
    );

    expect(
      within(row).getByText("Disabled"),
    ).toBeTruthy();

    expect(
      within(row).getByText(
        "No current result",
      ),
    ).toBeTruthy();
  });
});

describe("Monitoring overview filters", () => {
  it("searches check names case-insensitively", async () => {
    const request = vi
      .spyOn(
        api,
        "listMonitoringChecks",
      )
      .mockResolvedValue(collection);

    renderOverview();

    await screen.findByText(
      healthy.name,
    );

    fireEvent.change(
      screen.getByLabelText(
        "Search checks",
      ),

      {
        target: {
          value: "  nas  ",
        },
      },
    );

    expect(
      screen.getByText(healthy.name),
    ).toBeTruthy();

    expect(
      screen.queryByText(
        unhealthy.name,
      ),
    ).toBeNull();

    expect(
      screen.getByText(
        "Showing 1 of 4 checks",
      ),
    ).toBeTruthy();

    expect(request).toHaveBeenCalledOnce();
  });

  it("searches configured destinations", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue(collection);

    renderOverview();

    await screen.findByText(
      healthy.name,
    );

    fireEvent.change(
      screen.getByLabelText(
        "Search checks",
      ),

      {
        target: {
          value: "192.168.1.20:22",
        },
      },
    );

    expect(
      screen.getByText(
        unhealthy.name,
      ),
    ).toBeTruthy();

    expect(
      screen.queryByText(
        healthy.name,
      ),
    ).toBeNull();
  });

  it("filters by authoritative health state", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue(collection);

    renderOverview();

    await screen.findByText(
      healthy.name,
    );

    fireEvent.change(
      screen.getByLabelText(
        "Health state",
      ),

      {
        target: {
          value: "unknown",
        },
      },
    );

    expect(
      screen.getByText(unknown.name),
    ).toBeTruthy();

    expect(
      screen.queryByText(
        healthy.name,
      ),
    ).toBeNull();

    expect(
      screen.queryByText(
        unhealthy.name,
      ),
    ).toBeNull();

    // Summary counts remain global.
    const summary = within(
      screen.getByRole(
        "region",
        {
          name:
            "Monitoring health summary",
        },
      ),
    );

    expect(
      summary.getByText("4"),
    ).toBeTruthy();
  });

  it("combines filters and restores the collection when cleared", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue(collection);

    renderOverview();

    await screen.findByText(
      healthy.name,
    );

    fireEvent.change(
      screen.getByLabelText(
        "Search checks",
      ),

      {
        target: {
          value: "https",
        },
      },
    );

    fireEvent.change(
      screen.getByLabelText(
        "Health state",
      ),

      {
        target: {
          value: "unhealthy",
        },
      },
    );

    expect(
      screen.getByText(
        "No matching health checks",
      ),
    ).toBeTruthy();

    expect(
      screen.getByText(
        "Showing 0 of 4 checks",
      ),
    ).toBeTruthy();

    fireEvent.click(
      screen.getByRole(
        "button",
        { name: "Clear filters" },
      ),
    );

    expect(
      screen.getByText(
        "Showing 4 of 4 checks",
      ),
    ).toBeTruthy();

    expect(
      screen.getByText(healthy.name),
    ).toBeTruthy();

    expect(
      screen.getByText(unhealthy.name),
    ).toBeTruthy();
  });
});

describe("Monitoring overview request states", () => {
  it("displays a loading state before data is available", () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockImplementation(
      () =>
        new Promise<
          MonitoringListResponse
        >(() => {
          // Deliberately pending request.
        }),
    );

    renderOverview();

    expect(
      screen.getByRole(
        "heading",
        {
          name: "Loading monitoring checks",
        },
      ),
    ).toBeTruthy();

    expect(
      screen.queryByText(
        "No configured health checks",
      ),
    ).toBeNull();

    const summary = within(
      screen.getByRole(
        "region",
        {
          name:
            "Monitoring health summary",
        },
      ),
    );

    expect(
      summary.getAllByText("—"),
    ).toHaveLength(5);
  });

  it("displays an authoritative empty collection", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue({
      checks: [],

      total: 0,
    });

    renderOverview();

    expect(
      await screen.findByText(
        "No configured health checks",
      ),
    ).toBeTruthy();

    expect(
      screen.getByText(
        "Showing 0 of 0 checks",
      ),
    ).toBeTruthy();
  });

  it("does not present failed retrieval as an empty collection", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockRejectedValue(
      new APIError(
        "http",

        "Management request failed",

        503,
      ),
    );

    renderOverview();

    expect(
      await screen.findByRole(
        "heading",
        {
          name:
            "Monitoring information unavailable",
        },
      ),
    ).toBeTruthy();

    expect(
      screen.queryByText(
        "No configured health checks",
      ),
    ).toBeNull();

    expect(
      screen.getByText(
        "Monitoring check count unavailable",
      ),
    ).toBeTruthy();
  });

  it("refreshes the collection explicitly", async () => {
    const updated: MonitoringCheckStatus = {
      ...healthy,

      name: "Updated NAS HTTPS",

      revision: "4",

      state: "unknown",

      latest_result: null,
    };

    const request = vi
      .spyOn(
        api,
        "listMonitoringChecks",
      )
      .mockResolvedValueOnce(
        collection,
      )
      .mockResolvedValueOnce({
        checks: [updated],

        total: 1,
      });

    renderOverview();

    await screen.findByText(
      healthy.name,
    );

    fireEvent.click(
      screen.getByRole(
        "button",
        { name: "Refresh" },
      ),
    );

    expect(
      await screen.findByText(
        updated.name,
      ),
    ).toBeTruthy();

    expect(
      screen.getByText(
        "Showing 1 of 1 checks",
      ),
    ).toBeTruthy();

    expect(request).toHaveBeenCalledTimes(2);
  });

  it("retains last known checks after a refresh failure", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    )
      .mockResolvedValueOnce(
        collection,
      )
      .mockRejectedValueOnce(
        new APIError(
          "network",
          "Management request failed",
        ),
      );

    renderOverview();

    await screen.findByText(
      healthy.name,
    );

    fireEvent.click(
      screen.getByRole(
        "button",
        { name: "Refresh" },
      ),
    );

    expect(
      await screen.findByText(
        /Showing last known information/,
      ),
    ).toBeTruthy();

    expect(
      screen.getByText(healthy.name),
    ).toBeTruthy();

    expect(
      screen.getByText(
        "Showing 4 of 4 checks",
      ),
    ).toBeTruthy();
  });
});

describe("Monitoring navigation", () => {
  it("renders the registered monitoring route", async () => {
    vi.spyOn(
      api,
      "listMonitoringChecks",
    ).mockResolvedValue(collection);

    renderApplication("/monitoring");

    expect(
      await screen.findByText(
        healthy.name,
      ),
    ).toBeTruthy();

    const navigation =
      screen.getByRole(
        "navigation",
        {
          name: "Main navigation",
        },
      );

    const link = within(
      navigation,
    ).getByRole(
      "link",
      { name: "Monitoring" },
    );

    expect(
      link.getAttribute("href"),
    ).toBe("/monitoring");

    expect(
      link.getAttribute("aria-current"),
    ).toBe("page");
  });

  it("retrieves monitoring information when navigation opens the page", async () => {
    const request = vi
      .spyOn(
        api,
        "listMonitoringChecks",
      )
      .mockResolvedValue(collection);

    renderApplication("/missing-page");

    expect(
      screen.getByRole(
        "heading",
        {
          name: "Page not found",
        },
      ),
    ).toBeTruthy();

    expect(
      request,
    ).not.toHaveBeenCalled();

    fireEvent.click(
      screen.getByRole(
        "link",
        { name: "Monitoring" },
      ),
    );

    await screen.findByText(
      healthy.name,
    );

    await waitFor(() => {
      expect(
        request,
      ).toHaveBeenCalledOnce();
    });

    expect(
      screen.getByRole(
        "heading",
        { name: "Monitoring" },
      ),
    ).toBeTruthy();
  });
});
