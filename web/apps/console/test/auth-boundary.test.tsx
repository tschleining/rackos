// @vitest-environment jsdom

import {
  useEffect,
} from "react";

import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";

import {
  useQuery,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query";

import {
  MemoryRouter,
  useLocation,
  useNavigate,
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
  type AdministratorSession,
  type MonitoringCheckStatus,
  type MonitoringListResponse,
} from "@rackos/api-client";

import {
  AuthBoundary,
  AuthProvider,
  useAuth,
  type AuthClient,
} from "../src/features/auth";

import {
  api,
  bindManagementUnauthorized,
  captureManagementUnauthorized,
} from "../src/app/services";

import App from "../src/App";

import {
  monitoringKeys,
} from "../src/hooks/useMonitoring";

import {
  useMonitoringMutation,
} from "../src/features/monitoring/MonitoringMutationProvider";

const session: AdministratorSession = {
  administrator_id:
    "12345678-1234-4000-8000-123456789abc",

  created_at:
    "2026-11-27T12:00:00Z",

  last_activity_at:
    "2026-11-27T12:00:00Z",

  expires_at:
    "2026-11-28T00:00:00Z",

  idle_expires_at:
    "2026-11-27T12:30:00Z",
};

const protectedQueryKey = [
  "protected-test-data",
] as const;

function httpError(
  status: number,
): APIError {
  return new APIError(
    "http",
    "Synthetic authentication failure",
    status,
  );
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

function createClient() {
  return {
    getSession:
      vi.fn<AuthClient["getSession"]>(),

    login:
      vi.fn<AuthClient["login"]>(),

    logout:
      vi.fn<AuthClient["logout"]>(),

    recordActivity:
      vi.fn<AuthClient["recordActivity"]>(),
  };
}

function renderApplication(
  client: AuthClient,
  initialPath = "/devices",
) {
  const fetchProtected =
    vi.fn(async () => "Protected device data");

  const mounted = vi.fn();
  const unmounted = vi.fn();

  const queryClients: QueryClient[] = [];

  function ProtectedContent() {
    const location = useLocation();
    const queryClient = useQueryClient();

    const {
      logout,
      recordActivity,
    } = useAuth();

    const query = useQuery({
      queryKey: protectedQueryKey,
      queryFn: fetchProtected,
    });

    useEffect(() => {
      mounted();

      queryClients.push(queryClient);

      return () => {
        unmounted();
      };
    }, [queryClient]);

    return (
      <main>
        <h1>Protected application</h1>

        <p data-testid="current-path">
          {location.pathname}
        </p>

        <p>
          {query.data ?? "Loading data"}
        </p>
        <button
          type="button"
          onClick={() => {
            void recordActivity();
          }}
        >
          Record test activity
        </button>
        <button
          type="button"
          onClick={() => {
            void logout().catch(() => {
              // The authentication boundary
              // owns unavailable-state handling.
            });
          }}
        >
          Sign out
        </button>
      </main>
    );
  }

  const result = render(
    <MemoryRouter
      initialEntries={[initialPath]}
    >
      <AuthProvider client={client}>
        <AuthBoundary>
          <ProtectedContent />
        </AuthBoundary>
      </AuthProvider>
    </MemoryRouter>,
  );

  return {
    ...result,
    fetchProtected,
    mounted,
    unmounted,
    queryClients,
  };
}

function submitLogin(): void {
  fireEvent.change(
    screen.getByLabelText("Username"),
    {
      target: {
        value: "admin",
      },
    },
  );

  fireEvent.change(
    screen.getByLabelText("Password"),
    {
      target: {
        value: "synthetic-test-password",
      },
    },
  );

  fireEvent.submit(
    screen.getByRole("form", {
      name: "Administrator sign in",
    }),
  );
}

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("Protected application boundary", () => {
  it("does not mount protected components during session restoration", async () => {
    const client = createClient();

    const pending =
      deferred<AdministratorSession>();

    client.getSession.mockReturnValue(
      pending.promise,
    );

    const {
      mounted,
      fetchProtected,
    } = renderApplication(client);

    expect(
      screen.getByRole("heading", {
        name: "Checking session",
      }),
    ).toBeTruthy();

    expect(
      screen.queryByRole("heading", {
        name: "Protected application",
      }),
    ).toBeNull();

    expect(
      mounted,
    ).not.toHaveBeenCalled();

    expect(
      fetchProtected,
    ).not.toHaveBeenCalled();

    await act(async () => {
      pending.resolve(session);
    });

    await screen.findByText(
      "Protected device data",
    );

    expect(mounted).toHaveBeenCalledOnce();

    expect(
      fetchProtected,
    ).toHaveBeenCalledOnce();
  });

  it("renders login without fetching protected management data", async () => {
    const client = createClient();

    client.getSession.mockRejectedValue(
      httpError(401),
    );

    const {
      mounted,
      fetchProtected,
    } = renderApplication(client);

    await screen.findByRole("heading", {
      name: "Administrator sign in",
    });

    expect(
      mounted,
    ).not.toHaveBeenCalled();

    expect(
      fetchProtected,
    ).not.toHaveBeenCalled();
  });

  it("preserves a protected deep link after login", async () => {
    const client = createClient();

    client.getSession.mockRejectedValue(
      httpError(401),
    );

    client.login.mockResolvedValue(
      session,
    );

    const path =
      "/devices/12345678-1234-4000-8000-123456789abc/performance";

    renderApplication(client, path);

    await screen.findByRole("heading", {
      name: "Administrator sign in",
    });

    submitLogin();

    await screen.findByRole("heading", {
      name: "Protected application",
    });

    expect(
      screen.getByTestId("current-path")
        .textContent,
    ).toBe(path);

    expect(
      screen.queryByLabelText("Password"),
    ).toBeNull();

    expect(
      client.login,
    ).toHaveBeenCalledOnce();
  });

  it("fails closed when authentication is unavailable", async () => {
    const client = createClient();

    client.getSession.mockRejectedValue(
      httpError(503),
    );

    const {
      mounted,
      fetchProtected,
    } = renderApplication(client);

    await screen.findByRole("heading", {
      name: "Authentication unavailable",
    });

    expect(
      screen.queryByLabelText("Password"),
    ).toBeNull();

    expect(
      mounted,
    ).not.toHaveBeenCalled();

    expect(
      fetchProtected,
    ).not.toHaveBeenCalled();
  });

  it("allows session verification to be retried", async () => {
    const client = createClient();

    client.getSession
      .mockRejectedValueOnce(
        httpError(503),
      )
      .mockResolvedValueOnce(
        session,
      );

    const {
      fetchProtected,
    } = renderApplication(client);

    await screen.findByRole("heading", {
      name: "Authentication unavailable",
    });

    fireEvent.click(
      screen.getByRole("button", {
        name: "Check session again",
      }),
    );

    await screen.findByText(
      "Protected device data",
    );

    expect(
      client.getSession,
    ).toHaveBeenCalledTimes(2);

    expect(
      fetchProtected,
    ).toHaveBeenCalledOnce();
  });

  it("unmounts protected content when authentication becomes invalid", async () => {
    const client = createClient();

    const pending =
      deferred<AdministratorSession>();

    client.getSession
      .mockResolvedValueOnce(session)
      .mockReturnValueOnce(
        pending.promise,
      );

    const {
      unmounted,
    } = renderApplication(client);

    await screen.findByText(
      "Protected device data",
    );

    const notify =
      captureManagementUnauthorized();

    expect(notify).toBeDefined();

    act(() => {
      notify?.();
    });

    expect(
      screen.getByRole("heading", {
        name: "Checking session",
      }),
    ).toBeTruthy();

    expect(
      screen.queryByText(
        "Protected device data",
      ),
    ).toBeNull();

    expect(
      unmounted,
    ).toHaveBeenCalledOnce();

    await act(async () => {
      pending.reject(httpError(401));
    });

    expect(
      screen.getByRole("heading", {
        name: "Administrator sign in",
      }),
    ).toBeTruthy();
  });

  it("removes protected content immediately during logout", async () => {
    const client = createClient();

    const pending = deferred<void>();

    client.getSession.mockResolvedValue(
      session,
    );

    client.logout.mockReturnValue(
      pending.promise,
    );

    renderApplication(client);

    await screen.findByText(
      "Protected device data",
    );

    fireEvent.click(
      screen.getByRole("button", {
        name: "Sign out",
      }),
    );

    expect(
      screen.getByRole("heading", {
        name: "Signing out",
      }),
    ).toBeTruthy();

    expect(
      screen.queryByText(
        "Protected device data",
      ),
    ).toBeNull();

    await act(async () => {
      pending.resolve(undefined);
    });

    expect(
      screen.getByRole("heading", {
        name: "Administrator sign in",
      }),
    ).toBeTruthy();
  });

  it("does not restore protected content after uncertain logout", async () => {
    const client = createClient();

    client.getSession.mockResolvedValue(
      session,
    );

    client.logout.mockRejectedValue(
      httpError(503),
    );

    renderApplication(client);

    await screen.findByText(
      "Protected device data",
    );

    fireEvent.click(
      screen.getByRole("button", {
        name: "Sign out",
      }),
    );

    await screen.findByRole("heading", {
      name: "Authentication unavailable",
    });

    expect(
      screen.queryByText(
        "Protected device data",
      ),
    ).toBeNull();
  });
});

describe("Authenticated application generations", () => {
  it("creates a fresh query cache after another login", async () => {
    const client = createClient();

    client.getSession.mockResolvedValue(
      session,
    );

    client.logout.mockResolvedValue(
      undefined,
    );

    client.login.mockResolvedValue(
      session,
    );

    const {
      queryClients,
      fetchProtected,
    } = renderApplication(client);

    await screen.findByText(
      "Protected device data",
    );

    const originalClient =
      queryClients[0];

    expect(originalClient).toBeDefined();

    act(() => {
      originalClient?.setQueryData(
        protectedQueryKey,
        "Previous session data",
      );
    });

    await screen.findByText(
      "Previous session data",
    );

    fireEvent.click(
      screen.getByRole("button", {
        name: "Sign out",
      }),
    );

    await screen.findByRole("heading", {
      name: "Administrator sign in",
    });

    submitLogin();

    await screen.findByText(
      "Protected device data",
    );

    expect(queryClients).toHaveLength(2);

    expect(
      queryClients[1],
    ).not.toBe(originalClient);

    expect(
      queryClients[1]?.getQueryData(
        protectedQueryKey,
      ),
    ).toBe("Protected device data");

    expect(
      screen.queryByText(
        "Previous session data",
      ),
    ).toBeNull();

    expect(
      fetchProtected,
    ).toHaveBeenCalledTimes(2);
  });

  it("replaces the query cache after rapid session revalidation", async () => {
    const client = createClient();

    // Both restorations return identical
    // metadata. Session identity alone
    // cannot determine cache ownership.
    client.getSession.mockResolvedValue(
      session,
    );

    const {
      queryClients,
      mounted,
      fetchProtected,
    } = renderApplication(client);

    await screen.findByText(
      "Protected device data",
    );

    const originalClient =
      queryClients[0];

    const notify =
      captureManagementUnauthorized();

    await act(async () => {
      notify?.();
    });

    await waitFor(() => {
      expect(
        fetchProtected,
      ).toHaveBeenCalledTimes(2);
    });

    expect(
      client.getSession,
    ).toHaveBeenCalledTimes(2);

    expect(
      mounted,
    ).toHaveBeenCalledTimes(2);

    expect(queryClients).toHaveLength(2);

    expect(
      queryClients[1],
    ).not.toBe(originalClient);
  });
});

describe("Management authentication observer binding", () => {
  it("removes the observer when the authentication boundary unmounts", async () => {
    const client = createClient();

    client.getSession.mockResolvedValue(
      session,
    );

    const {
      unmount,
    } = renderApplication(client);

    await screen.findByText(
      "Protected device data",
    );

    expect(
      captureManagementUnauthorized(),
    ).toBeDefined();

    unmount();

    expect(
      captureManagementUnauthorized(),
    ).toBeUndefined();
  });

  it("does not remove a replacement binding during obsolete cleanup", () => {
    const firstNotification = vi.fn();
    const secondNotification = vi.fn();

    const releaseFirst =
      bindManagementUnauthorized(
        () => firstNotification,
      );

    const releaseSecond =
      bindManagementUnauthorized(
        () => secondNotification,
      );

    try {
      releaseFirst();

      expect(
        captureManagementUnauthorized(),
      ).toBe(secondNotification);
    } finally {
      releaseSecond();
      releaseFirst();
    }

    expect(
      captureManagementUnauthorized(),
    ).toBeUndefined();
  });
});
describe("Activity renewal cache preservation", () => {
  it("preserves the protected application and cache after activity renewal", async () => {
    const client = createClient();

    client.getSession.mockResolvedValue(
      session,
    );

    client.recordActivity.mockResolvedValue({
      ...session,

      last_activity_at:
        "2026-11-27T12:10:00Z",

      idle_expires_at:
        "2026-11-27T12:40:00Z",
    });

    const {
      queryClients,
      fetchProtected,
      mounted,
      unmounted,
    } = renderApplication(client);

    await screen.findByText(
      "Protected device data",
    );

    const originalClient =
      queryClients[0];

    expect(originalClient).toBeDefined();

    act(() => {
      originalClient?.setQueryData(
        protectedQueryKey,
        "Active session cached data",
      );
    });

    await screen.findByText(
      "Active session cached data",
    );

    await act(async () => {
      fireEvent.click(
        screen.getByRole("button", {
          name: "Record test activity",
        }),
      );
    });

    expect(
      client.recordActivity,
    ).toHaveBeenCalledOnce();

    expect(
      client.getSession,
    ).toHaveBeenCalledOnce();

    expect(mounted).toHaveBeenCalledOnce();

    expect(
      unmounted,
    ).not.toHaveBeenCalled();

    expect(queryClients).toHaveLength(1);

    expect(queryClients[0]).toBe(
      originalClient,
    );

    expect(
      originalClient?.getQueryData(
        protectedQueryKey,
      ),
    ).toBe(
      "Active session cached data",
    );

    expect(
      fetchProtected,
    ).toHaveBeenCalledOnce();

    expect(
      screen.getByText(
        "Active session cached data",
      ),
    ).toBeTruthy();
  });
});

const monitoringCheckID =
  "00000000-0000-4000-8000-000000000001";

const monitoringCheck:
  MonitoringCheckStatus = {
    id: monitoringCheckID,

    revision: "1",

    name: "Protected NAS check",

    type: "tcp",

    address: "192.168.1.10",

    port: 443,

    path: "",
    server_name: "",

    interval_seconds: 60,
    timeout_seconds: 5,

    enabled: false,

    state: "disabled",

    created_at:
      "2026-11-30T12:00:00Z",

    updated_at:
      "2026-11-30T12:00:00Z",

    latest_result: null,
  };

function monitoringCollection(
  ...checks: MonitoringCheckStatus[]
): MonitoringListResponse {
  return {
    checks,
    total: checks.length,
  };
}

function mockMonitoringApplicationRequests() {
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

  const list = vi
    .spyOn(
      api,
      "listMonitoringChecks",
    )
    .mockResolvedValue(
      monitoringCollection(
        monitoringCheck,
      ),
    );

  const detail = vi
    .spyOn(
      api,
      "getMonitoringCheck",
    )
    .mockResolvedValue(
      monitoringCheck,
    );

  const history = vi
    .spyOn(
      api,
      "getMonitoringHistory",
    )
    .mockResolvedValue({
      results: [],
      next_cursor: null,
    });

  return {
    list,
    detail,
    history,
  };
}

/**
 * Render the actual authenticated RackOS
 * application, including the production
 * protected query and mutation providers.
 */
function renderMonitoringApplication(
  client: AuthClient,

  path = "/monitoring",
) {
  const queryClients: QueryClient[] = [];

  function MonitoringSessionProbe() {
    const queryClient =
      useQueryClient();

    const mutation =
      useMonitoringMutation();

    const navigate =
      useNavigate();

    useEffect(() => {
      queryClients.push(queryClient);
    }, [queryClient]);

    return (
      <>
        <output data-testid="monitoring-mutation-phase">
          {mutation.phase}
        </output>

        <output data-testid="monitoring-mutation-outcome">
          {mutation.outcome === null
            ? "none"
            : `${mutation.outcome.action}:${mutation.outcome.kind}`}
        </output>

        <button
          type="button"
          onClick={() => {
            void navigate(
              "/unrelated-test-route",
            );
          }}
        >
          Leave monitoring workspace
        </button>
      </>
    );
  }

  const view = render(
    <MemoryRouter initialEntries={[path]}>
      <AuthProvider client={client}>
        <AuthBoundary>
          <MonitoringSessionProbe />

          <App />
        </AuthBoundary>
      </AuthProvider>
    </MemoryRouter>,
  );

  return {
    ...view,
    queryClients,
  };
}

function fillMonitoringCreation(): void {
  fireEvent.change(
    screen.getByLabelText("Check name"),

    {
      target: {
        value: monitoringCheck.name,
      },
    },
  );

  fireEvent.change(
    screen.getByLabelText("Target address"),

    {
      target: {
        value: monitoringCheck.address,
      },
    },
  );

  fireEvent.change(
    screen.getByLabelText("Target port"),

    {
      target: {
        value: String(
          monitoringCheck.port,
        ),
      },
    },
  );
}

async function waitForMonitoringButton(
  name: string,
): Promise<HTMLButtonElement> {
  const button =
    await screen.findByRole(
      "button",
      { name },
    ) as HTMLButtonElement;

  await waitFor(() => {
    expect(button.disabled).toBe(false);
  });

  return button;
}


describe("Monitoring authentication boundary", () => {
  it.each([
    "/monitoring",

    "/monitoring/new",

    `/monitoring/${monitoringCheckID}`,

    `/monitoring/${monitoringCheckID}/edit`,
  ])("protects unauthenticated route %s", async (path) => {
    const client = createClient();

    client.getSession.mockRejectedValue(
      httpError(401),
    );

    const {
      list,
      detail,
      history,
    } = mockMonitoringApplicationRequests();

    const {
      queryClients,
    } = renderMonitoringApplication(
      client,
      path,
    );

    await screen.findByRole("heading", {
      name: "Administrator sign in",
    });

    expect(
      list,
    ).not.toHaveBeenCalled();

    expect(
      detail,
    ).not.toHaveBeenCalled();

    expect(
      history,
    ).not.toHaveBeenCalled();

    expect(
      queryClients,
    ).toHaveLength(0);

    expect(
      screen.queryByRole("navigation", {
        name: "Main navigation",
      }),
    ).toBeNull();

    expect(
      screen.queryByRole("form", {
        name: "Monitoring configuration",
      }),
    ).toBeNull();
  });

  it("does not retrieve monitoring information during session restoration", async () => {
    const client = createClient();

    const pending =
      deferred<AdministratorSession>();

    client.getSession.mockReturnValue(
      pending.promise,
    );

    const {
      list,
      detail,
      history,
    } = mockMonitoringApplicationRequests();

    renderMonitoringApplication(
      client,
    );

    expect(
      screen.getByRole("heading", {
        name: "Checking session",
      }),
    ).toBeTruthy();

    expect(
      list,
    ).not.toHaveBeenCalled();

    expect(
      detail,
    ).not.toHaveBeenCalled();

    expect(
      history,
    ).not.toHaveBeenCalled();

    await act(async () => {
      pending.resolve(session);
    });

    expect(
      await screen.findByRole("link", {
        name: monitoringCheck.name,
      }),
    ).toBeTruthy();

    expect(list).toHaveBeenCalledOnce();
  });

  it("preserves a monitoring edit deep link after login", async () => {
    const client = createClient();

    client.getSession.mockRejectedValue(
      httpError(401),
    );

    client.login.mockResolvedValue(
      session,
    );

    const {
      list,
      detail,
      history,
    } = mockMonitoringApplicationRequests();

    renderMonitoringApplication(
      client,

      `/monitoring/${monitoringCheckID}/edit`,
    );

    await screen.findByRole("heading", {
      name: "Administrator sign in",
    });

    expect(
      detail,
    ).not.toHaveBeenCalled();

    submitLogin();

    await screen.findByRole("heading", {
      name: "Edit monitoring check",
    });

    const nameInput =
      await screen.findByLabelText(
        "Check name",
      ) as HTMLInputElement;

    expect(nameInput.value).toBe(
      monitoringCheck.name,
    );

    expect(
      detail,
    ).toHaveBeenCalledWith(
      monitoringCheckID,

      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(
      list,
    ).not.toHaveBeenCalled();

    expect(
      history,
    ).not.toHaveBeenCalled();

    expect(
      client.login,
    ).toHaveBeenCalledOnce();
  });

  it("keeps monitoring inaccessible when authentication is unavailable", async () => {
    const client = createClient();

    client.getSession.mockRejectedValue(
      httpError(503),
    );

    const {
      list,
      detail,
      history,
    } = mockMonitoringApplicationRequests();

    renderMonitoringApplication(
      client,

      `/monitoring/${monitoringCheckID}`,
    );

    await screen.findByRole("heading", {
      name: "Authentication unavailable",
    });

    expect(
      list,
    ).not.toHaveBeenCalled();

    expect(
      detail,
    ).not.toHaveBeenCalled();

    expect(
      history,
    ).not.toHaveBeenCalled();

    expect(
      screen.queryByRole("button", {
        name: "Enable check",
      }),
    ).toBeNull();

    expect(
      screen.queryByRole("button", {
        name: "Delete check",
      }),
    ).toBeNull();
  });
});

describe("Monitoring session isolation", () => {
  it("aborts outstanding monitoring reads and discards late responses after another login", async () => {
    const client = createClient();

    client.getSession.mockResolvedValue(
      session,
    );

    client.logout.mockResolvedValue(
      undefined,
    );

    client.login.mockResolvedValue(
      session,
    );

    const pending =
      deferred<MonitoringListResponse>();

    const replacementCheck:
      MonitoringCheckStatus = {
        ...monitoringCheck,

        name: "Replacement session check",
      };

    const {
      list,
    } = mockMonitoringApplicationRequests();

    list
      .mockReturnValueOnce(
        pending.promise,
      )
      .mockResolvedValue(
        monitoringCollection(
          replacementCheck,
        ),
      );

    const {
      queryClients,
    } = renderMonitoringApplication(
      client,
    );

    await waitFor(() => {
      expect(list).toHaveBeenCalledOnce();
    });

    const originalClient =
      queryClients[0];

    expect(
      originalClient,
    ).toBeDefined();

    const originalSignal =
      list.mock.calls[0]?.[0]?.signal;

    expect(
      originalSignal?.aborted,
    ).toBe(false);

    const obsoleteUnauthorized =
      captureManagementUnauthorized();

    expect(
      obsoleteUnauthorized,
    ).toBeDefined();

    fireEvent.click(
      screen.getByRole("button", {
        name: "Sign out",
      }),
    );

    await screen.findByRole("heading", {
      name: "Administrator sign in",
    });

    await waitFor(() => {
      expect(
        originalSignal?.aborted,
      ).toBe(true);

      expect(
        originalClient
          ?.getQueryCache()
          .getAll(),
      ).toHaveLength(0);
    });

    submitLogin();

    await screen.findByRole("link", {
      name: replacementCheck.name,
    });

    expect(queryClients).toHaveLength(2);

    expect(
      queryClients[1],
    ).not.toBe(originalClient);

    // Simulate a transport that completes
    // despite its abort signal.
    await act(async () => {
      pending.resolve(
        monitoringCollection(
          monitoringCheck,
        ),
      );

      await pending.promise;

      // A late HTTP 401 notification
      // from the retired generation
      // must also be ignored.
      obsoleteUnauthorized?.();
    });

    expect(
      screen.queryByRole("link", {
        name: monitoringCheck.name,
      }),
    ).toBeNull();

    expect(
      screen.getByRole("link", {
        name: replacementCheck.name,
      }),
    ).toBeTruthy();

    expect(
      originalClient?.getQueryData(
        monitoringKeys.list(),
      ),
    ).toBeUndefined();

    expect(
      queryClients[1]?.getQueryData(
        monitoringKeys.list(),
      ),
    ).toEqual(
      monitoringCollection(
        replacementCheck,
      ),
    );

    expect(
      client.getSession,
    ).toHaveBeenCalledOnce();

    expect(
      list,
    ).toHaveBeenCalledTimes(2);
  });

  it("does not allow a late creation response to affect a replacement session", async () => {
    const client = createClient();

    client.getSession.mockResolvedValue(
      session,
    );

    client.logout.mockResolvedValue(
      undefined,
    );

    client.login.mockResolvedValue(
      session,
    );

    const pending =
      deferred<MonitoringCheckStatus>();

    const {
      list,
      detail,
    } = mockMonitoringApplicationRequests();

    const create = vi
      .spyOn(
        api,
        "createMonitoringCheck",
      )
      .mockReturnValue(
        pending.promise,
      );

    const {
      queryClients,
    } = renderMonitoringApplication(
      client,

      "/monitoring/new",
    );

    await screen.findByRole("heading", {
      name: "Create monitoring check",
    });

    fillMonitoringCreation();

    fireEvent.click(
      await waitForMonitoringButton(
        "Create check",
      ),
    );

    await waitFor(() => {
      expect(
        create,
      ).toHaveBeenCalledOnce();
    });

    const requestSignal =
      create.mock.calls[0]?.[1]?.signal;

    expect(
      requestSignal?.aborted,
    ).toBe(false);

    const originalClient =
      queryClients[0];

    fireEvent.click(
      screen.getByRole("button", {
        name: "Sign out",
      }),
    );

    await screen.findByRole("heading", {
      name: "Administrator sign in",
    });

    await waitFor(() => {
      expect(
        requestSignal?.aborted,
      ).toBe(true);
    });

    submitLogin();

    await screen.findByRole("heading", {
      name: "Create monitoring check",
    });

    expect(queryClients).toHaveLength(2);

    expect(
      queryClients[1],
    ).not.toBe(originalClient);

    expect(
      screen.getByTestId(
        "monitoring-mutation-phase",
      ).textContent,
    ).toBe("idle");

    expect(
      (
        screen.getByLabelText(
          "Check name",
        ) as HTMLInputElement
      ).value,
    ).toBe("");

    // The obsolete operation finishes
    // after the new session is active.
    await act(async () => {
      pending.resolve(
        monitoringCheck,
      );

      await pending.promise;
    });

    expect(
      screen.getByRole("heading", {
        name: "Create monitoring check",
      }),
    ).toBeTruthy();

    expect(
      screen.getByTestId(
        "monitoring-mutation-outcome",
      ).textContent,
    ).toBe("none");

    expect(
      screen.queryByText(
        "Creation committed.",
      ),
    ).toBeNull();

    // The retired coordinator must not
    // initiate recovery reads.
    expect(
      list,
    ).not.toHaveBeenCalled();

    expect(
      detail,
    ).not.toHaveBeenCalled();

    expect(
      create,
    ).toHaveBeenCalledOnce();

    expect(
      (
        await waitForMonitoringButton(
          "Create check",
        )
      ).disabled,
    ).toBe(false);
  });

  it("retires uncertain creation review state when the authenticated session ends", async () => {
    const client = createClient();

    client.getSession.mockResolvedValue(
      session,
    );

    client.logout.mockResolvedValue(
      undefined,
    );

    client.login.mockResolvedValue(
      session,
    );

    mockMonitoringApplicationRequests();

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

    renderMonitoringApplication(
      client,

      "/monitoring/new",
    );

    await screen.findByRole("heading", {
      name: "Create monitoring check",
    });

    fillMonitoringCreation();

    fireEvent.click(
      await waitForMonitoringButton(
        "Create check",
      ),
    );

    await screen.findByText(
      /A check may have been created/,
    );

    await waitFor(() => {
      expect(
        screen.getByTestId(
          "monitoring-mutation-phase",
        ).textContent,
      ).toBe("idle");
    });

    expect(
      (
        screen.getByRole("button", {
          name: "Create check",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);

    fireEvent.click(
      screen.getByRole("button", {
        name: "Sign out",
      }),
    );

    await screen.findByRole("heading", {
      name: "Administrator sign in",
    });

    submitLogin();

    await screen.findByRole("heading", {
      name: "Create monitoring check",
    });

    expect(
      screen.getByTestId(
        "monitoring-mutation-outcome",
      ).textContent,
    ).toBe("none");

    expect(
      screen.queryByText(
        /A check may have been created/,
      ),
    ).toBeNull();

    expect(
      (
        await waitForMonitoringButton(
          "Create check",
        )
      ).disabled,
    ).toBe(false);

    expect(
      create,
    ).toHaveBeenCalledOnce();
  });
});

describe("Monitoring operation navigation isolation", () => {
  it("completes deletion without redirecting an administrator who has left monitoring", async () => {
    const client = createClient();

    client.getSession.mockResolvedValue(
      session,
    );

    const {
      list,
      detail,
      history,
    } = mockMonitoringApplicationRequests();

    const pending =
      deferred<void>();

    let deleted = false;

    detail.mockImplementation(
      async () => {
        if (deleted) {
          throw httpError(404);
        }

        return monitoringCheck;
      },
    );

    list.mockImplementation(
      async () =>
        deleted
          ? monitoringCollection()
          : monitoringCollection(
              monitoringCheck,
            ),
    );

    history.mockImplementation(
      async () => {
        if (deleted) {
          throw httpError(404);
        }

        return {
          results: [],
          next_cursor: null,
        };
      },
    );

    const remove = vi
      .spyOn(
        api,
        "deleteMonitoringCheck",
      )
      .mockImplementation(
        async () => {
          await pending.promise;

          deleted = true;
        },
      );

    const {
      queryClients,
    } = renderMonitoringApplication(
      client,

      `/monitoring/${monitoringCheckID}`,
    );

    await screen.findByText(
      "No retained executions",
    );

    fireEvent.click(
      await waitForMonitoringButton(
        "Delete check",
      ),
    );

    fireEvent.click(
      await waitForMonitoringButton(
        "Confirm deletion",
      ),
    );

    await waitFor(() => {
      expect(
        remove,
      ).toHaveBeenCalledOnce();
    });

    fireEvent.click(
      screen.getByRole("button", {
        name: "Leave monitoring workspace",
      }),
    );

    await screen.findByRole("heading", {
      name: "Page not found",
    });

    // Route navigation does not retire
    // the authenticated operation.
    expect(
      remove.mock.calls[0]?.[2]
        ?.signal?.aborted,
    ).toBe(false);

    await act(async () => {
      pending.resolve(undefined);
    });

    // Wait for both the operation and
    // authoritative recovery to finish.
    await waitFor(() => {
      expect(
        screen.getByTestId(
          "monitoring-mutation-phase",
        ).textContent,
      ).toBe("idle");

      expect(
        screen.getByTestId(
          "monitoring-mutation-outcome",
        ).textContent,
      ).toBe("delete:committed");
    });

    expect(
      screen.getByRole("heading", {
        name: "Page not found",
      }),
    ).toBeTruthy();

    expect(
      screen.queryByRole("heading", {
        name: "Monitoring",
      }),
    ).toBeNull();

    expect(
      queryClients,
    ).toHaveLength(1);

    expect(
      remove,
    ).toHaveBeenCalledOnce();

    expect(
      queryClients[0]?.getQueryData(
        monitoringKeys.list(),
      ),
    ).toEqual(
      monitoringCollection(),
    );

    expect(
      queryClients[0]?.getQueryData(
        monitoringKeys.history(
          monitoringCheckID,
        ),
      ),
    ).toBeUndefined();

    // Returning to monitoring exposes
    // the completed operation outcome.
    fireEvent.click(
      screen.getByRole("link", {
        name: "Monitoring",
      }),
    );

    expect(
      await screen.findByText(
        "Deletion committed.",
      ),
    ).toBeTruthy();

    expect(
      screen.getByText(
        "No configured health checks",
      ),
    ).toBeTruthy();
  });
});
