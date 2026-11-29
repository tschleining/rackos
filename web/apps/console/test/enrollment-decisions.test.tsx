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
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";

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
  type Enrollment,
} from "@rackos/api-client";

import { api } from "../src/app/services";

import {
  EnrollmentDecisionControls,
} from "../src/features/enrollment/EnrollmentDecisionControls";

const enrollmentID =
  "0000000000000000000000000000001a";

const pending: Enrollment = {
  id: enrollmentID,

  hostname: "test-host",
  os: "linux",
  architecture: "amd64",
  agent_version: "0.1.0-test",

  state: "pending",

  created_at: "2026-11-29T12:00:00Z",
  expires_at: "2026-11-30T12:00:00Z",
};

const approved: Enrollment = {
  ...pending,

  state: "approved",

  decision_by:
    "12345678-1234-4000-8000-123456789abc",

  decision_at:
    "2026-11-29T12:05:00Z",
};

const rejected: Enrollment = {
  ...approved,
  state: "rejected",
};

const completed: Enrollment = {
  ...approved,

  state: "completed",

  completed_device_id:
    "11111111-1111-4111-8111-111111111111",

  completed_at:
    "2026-11-29T12:06:00Z",
};

const clients: QueryClient[] = [];

const originalShowModal =
  Object.getOwnPropertyDescriptor(
    HTMLDialogElement.prototype,
    "showModal",
  );

const originalClose =
  Object.getOwnPropertyDescriptor(
    HTMLDialogElement.prototype,
    "close",
  );

beforeEach(() => {
  // Component tests simulate native dialog opening.
  // Focus trapping and actual browser modal behavior
  // are verified separately by Playwright.
  Object.defineProperty(
    HTMLDialogElement.prototype,
    "showModal",
    {
      configurable: true,
      writable: true,

      value: function (
        this: HTMLDialogElement,
      ) {
        this.setAttribute("open", "");
      },
    },
  );

  Object.defineProperty(
    HTMLDialogElement.prototype,
    "close",
    {
      configurable: true,
      writable: true,

      value: function (
        this: HTMLDialogElement,
      ) {
        this.removeAttribute("open");
      },
    },
  );

  vi.spyOn(onlineManager, "isOnline")
    .mockReturnValue(true);
});

afterEach(() => {
  cleanup();

  for (const client of clients) {
    client.clear();
  }

  clients.length = 0;

  if (originalShowModal) {
    Object.defineProperty(
      HTMLDialogElement.prototype,
      "showModal",
      originalShowModal,
    );
  } else {
    Reflect.deleteProperty(
      HTMLDialogElement.prototype,
      "showModal",
    );
  }

  if (originalClose) {
    Object.defineProperty(
      HTMLDialogElement.prototype,
      "close",
      originalClose,
    );
  } else {
    Reflect.deleteProperty(
      HTMLDialogElement.prototype,
      "close",
    );
  }

  vi.restoreAllMocks();
});

function renderControls(
  record: Enrollment = pending,
  ready = true,
) {
  const client = new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
      },

      mutations: {
        retry: false,
      },
    },
  });

  clients.push(client);

  const refresh = vi.fn<() => Promise<boolean>>()
    .mockResolvedValue(true);

  function controls(
    current: Enrollment,
    currentReady: boolean,
  ) {
    return (
      <QueryClientProvider client={client}>
        <EnrollmentDecisionControls
          record={current}
          ready={currentReady}
          onRefresh={refresh}
        />
      </QueryClientProvider>
    );
  }

  const rendered = render(
    controls(record, ready),
  );

  return {
    ...rendered,

    refresh,

    update(
      current: Enrollment,
      currentReady = true,
    ) {
      rendered.rerender(
        controls(current, currentReady),
      );
    },
  };
}

function openConfirmation(
  action: "Approve" | "Reject",
) {
  fireEvent.click(
    screen.getByRole("button", {
      name: action,
    }),
  );

  return screen.getByRole("dialog", {
    name: `${action} enrollment?`,
  });
}

function disabledButton(name: string): boolean {
  return (
    screen.getByRole("button", {
      name,
    }) as HTMLButtonElement
  ).disabled;
}

describe("Enrollment decision confirmation", () => {
  it("opens approval confirmation without submitting a decision", () => {
    const approve = vi.spyOn(
      api,
      "approveEnrollment",
    );

    const { refresh } = renderControls();

    const dialog = openConfirmation("Approve");

    expect(
      within(dialog).getByText(enrollmentID),
    ).toBeTruthy();

    expect(
      within(dialog).getByText("test-host"),
    ).toBeTruthy();

    expect(
      within(dialog).getByText(
        /Agent metadata is unverified/,
      ),
    ).toBeTruthy();

    expect(approve).not.toHaveBeenCalled();
    expect(refresh).not.toHaveBeenCalled();
  });

  it("cancels approval without submitting a mutation", () => {
    const approve = vi.spyOn(
      api,
      "approveEnrollment",
    );

    const { refresh } = renderControls();

    const dialog = openConfirmation("Approve");

    fireEvent.click(
      within(dialog).getByRole("button", {
        name: "Cancel",
      }),
    );

    expect(
      screen.queryByRole("dialog"),
    ).toBeNull();

    expect(approve).not.toHaveBeenCalled();
    expect(refresh).not.toHaveBeenCalled();
  });

  it("cancels rejection when the dialog receives a cancel event", () => {
    const reject = vi.spyOn(
      api,
      "rejectEnrollment",
    );

    renderControls();

    const dialog = openConfirmation("Reject");

    fireEvent(
      dialog,
      new Event("cancel", {
        cancelable: true,
      }),
    );

    expect(
      screen.queryByRole("dialog"),
    ).toBeNull();

    expect(reject).not.toHaveBeenCalled();
  });

  it("disables decisions without current enrollment information", () => {
    renderControls(pending, false);

    expect(disabledButton("Approve")).toBe(true);
    expect(disabledButton("Reject")).toBe(true);
  });

  it("disables confirmation if enrollment information becomes stale", () => {
    const approve = vi.spyOn(
      api,
      "approveEnrollment",
    );

    const { update } = renderControls();

    openConfirmation("Approve");

    update(pending, false);

    expect(
      disabledButton("Approve enrollment"),
    ).toBe(true);

    fireEvent.click(
      screen.getByRole("button", {
        name: "Approve enrollment",
      }),
    );

    expect(approve).not.toHaveBeenCalled();
  });

  it("removes confirmation if another administrator decides first", () => {
    const approve = vi.spyOn(
      api,
      "approveEnrollment",
    );

    const { update } = renderControls();

    openConfirmation("Approve");

    update(rejected);

    expect(
      screen.queryByRole("dialog"),
    ).toBeNull();

    expect(
      screen.queryByRole("button", {
        name: "Approve",
      }),
    ).toBeNull();

    expect(approve).not.toHaveBeenCalled();
  });

  it.each([
    approved,
    rejected,
    completed,
    {
      ...pending,
      state: "expired" as const,
    },
  ])("does not offer decisions for $state requests", (record) => {
    renderControls(record);

    expect(
      screen.queryByRole("button", {
        name: "Approve",
      }),
    ).toBeNull();

    expect(
      screen.queryByRole("button", {
        name: "Reject",
      }),
    ).toBeNull();
  });
});

describe("Enrollment decision submission", () => {
  it("submits approval only after confirmation", async () => {
    const approve = vi.spyOn(
      api,
      "approveEnrollment",
    ).mockResolvedValue(approved);

    const { refresh, update } =
      renderControls();

    const dialog = openConfirmation("Approve");

    fireEvent.click(
      within(dialog).getByRole("button", {
        name: "Approve enrollment",
      }),
    );

    expect(
      await screen.findByText(
        "Enrollment approval committed.",
      ),
    ).toBeTruthy();

    expect(approve).toHaveBeenCalledExactlyOnceWith(
      enrollmentID,
      {
        signal: expect.any(AbortSignal),
      },
    );

    await waitFor(() => {
      expect(refresh).toHaveBeenCalledOnce();
    });

    // Simulate the parent's authoritative query
    // observing the agent's completed enrollment.
    update(completed);

    expect(
      screen.queryByRole("button", {
        name: "Approve",
      }),
    ).toBeNull();
  });

  it("submits rejection only after confirmation", async () => {
    const reject = vi.spyOn(
      api,
      "rejectEnrollment",
    ).mockResolvedValue(rejected);

    const { refresh, update } =
      renderControls();

    const dialog = openConfirmation("Reject");

    fireEvent.click(
      within(dialog).getByRole("button", {
        name: "Reject enrollment",
      }),
    );

    expect(
      await screen.findByText(
        "Enrollment rejection committed.",
      ),
    ).toBeTruthy();

    expect(reject).toHaveBeenCalledExactlyOnceWith(
      enrollmentID,
      {
        signal: expect.any(AbortSignal),
      },
    );

    await waitFor(() => {
      expect(refresh).toHaveBeenCalledOnce();
    });

    update(rejected);

    expect(
      screen.queryByRole("button", {
        name: "Reject",
      }),
    ).toBeNull();
  });

  it("prevents duplicate submissions while a decision is outstanding", async () => {
    let resolveDecision!:
      (record: Enrollment) => void;

    const approve = vi.spyOn(
      api,
      "approveEnrollment",
    ).mockImplementation(
      () =>
        new Promise<Enrollment>((resolve) => {
          resolveDecision = resolve;
        }),
    );

    const { refresh } = renderControls();

    const dialog = openConfirmation("Approve");

    const confirm = within(dialog).getByRole(
      "button",
      {
        name: "Approve enrollment",
      },
    );

    act(() => {
      fireEvent.click(confirm);
      fireEvent.click(confirm);
    });

    expect(approve).toHaveBeenCalledOnce();

    expect(disabledButton("Approve")).toBe(true);
    expect(disabledButton("Reject")).toBe(true);

    expect(refresh).not.toHaveBeenCalled();

    await act(async () => {
      resolveDecision(approved);
    });

    await waitFor(() => {
      expect(refresh).toHaveBeenCalledOnce();
    });

    expect(approve).toHaveBeenCalledOnce();
  });

  it("refreshes after a conflicting decision without retrying the mutation", async () => {
    const approve = vi.spyOn(
      api,
      "approveEnrollment",
    ).mockRejectedValue(
      new APIError(
        "http",
        "Management request failed",
        409,
      ),
    );

    const { refresh, update } =
      renderControls();

    const dialog = openConfirmation("Approve");

    fireEvent.click(
      within(dialog).getByRole("button", {
        name: "Approve enrollment",
      }),
    );

    expect(
      await screen.findByText(
        /This enrollment is no longer eligible/,
      ),
    ).toBeTruthy();

    await waitFor(() => {
      expect(refresh).toHaveBeenCalledOnce();
    });

    update(rejected);

    expect(approve).toHaveBeenCalledOnce();

    expect(
      screen.queryByRole("button", {
        name: "Approve",
      }),
    ).toBeNull();
  });

  it("keeps decisions disabled following a timeout until refresh succeeds", async () => {
    const approve = vi.spyOn(
      api,
      "approveEnrollment",
    ).mockRejectedValue(
      new APIError(
        "timeout",
        "Management request timed out",
      ),
    );

    const { refresh } = renderControls();

    refresh.mockResolvedValueOnce(false);

    const dialog = openConfirmation("Approve");

    fireEvent.click(
      within(dialog).getByRole("button", {
        name: "Approve enrollment",
      }),
    );

    const retry =
      await screen.findByRole("button", {
        name: "Refresh enrollment state",
      });

    expect(
      screen.getByText(
        /The decision could not be confirmed/,
      ),
    ).toBeTruthy();

    expect(disabledButton("Approve")).toBe(true);
    expect(disabledButton("Reject")).toBe(true);

    expect(approve).toHaveBeenCalledOnce();

    // Retry the read, never the decision.
    fireEvent.click(retry);

    await waitFor(() => {
      expect(
        disabledButton("Approve"),
      ).toBe(false);

      expect(
        disabledButton("Reject"),
      ).toBe(false);
    });

    expect(refresh).toHaveBeenCalledTimes(2);
    expect(approve).toHaveBeenCalledOnce();
  });

  it("blocks a decision when connectivity is lost before confirmation", () => {
    const approve = vi.spyOn(
      api,
      "approveEnrollment",
    );

    renderControls();

    const dialog = openConfirmation("Approve");

    vi.mocked(onlineManager.isOnline)
      .mockReturnValue(false);

    fireEvent.click(
      within(dialog).getByRole("button", {
        name: "Approve enrollment",
      }),
    );

    expect(approve).not.toHaveBeenCalled();

    expect(
      screen.getByText(
        "The console is offline. No decision was submitted.",
      ),
    ).toBeTruthy();

    expect(disabledButton("Approve")).toBe(true);
    expect(disabledButton("Reject")).toBe(true);
  });

  it("aborts an outstanding decision on unmount without refreshing a retired cache", async () => {
    let signal: AbortSignal | undefined;

    const approve = vi.spyOn(
      api,
      "approveEnrollment",
    ).mockImplementation(
      (_id, options) =>
        new Promise<Enrollment>(
          (_resolve, reject) => {
            signal = options?.signal;

            signal?.addEventListener(
              "abort",
              () => reject(
                new APIError(
                  "cancelled",
                  "Request cancelled",
                ),
              ),
              { once: true },
            );
          },
        ),
    );

    const { unmount, refresh } =
      renderControls();

    const dialog = openConfirmation("Approve");

    fireEvent.click(
      within(dialog).getByRole("button", {
        name: "Approve enrollment",
      }),
    );

    expect(signal?.aborted).toBe(false);

    unmount();

    expect(signal?.aborted).toBe(true);

    await act(async () => {
      await Promise.resolve();
    });

    expect(approve).toHaveBeenCalledOnce();
    expect(refresh).not.toHaveBeenCalled();
  });
});