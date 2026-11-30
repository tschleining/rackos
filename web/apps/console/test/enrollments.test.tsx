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
  type Enrollment,
  type EnrollmentListResponse,
} from "@rackos/api-client";

import { api } from "../src/app/services";

import {
  EnrollmentsPage,
} from "../src/pages/EnrollmentsPage";

import {
  EnrollmentDetailPage,
} from "../src/pages/EnrollmentDetailPage";

const enrollmentID =
  "0000000000000000000000000000001a";

const administratorID =
  "12345678-1234-4000-8000-123456789abc";

const deviceID =
  "11111111-1111-4111-8111-111111111111";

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

  decision_by: administratorID,
  decision_at: "2026-11-29T12:05:00Z",
};

const completed: Enrollment = {
  ...approved,
  state: "completed",

  completed_device_id: deviceID,
  completed_at: "2026-11-29T12:06:00Z",
};

const firstPageRecords: Enrollment[] =
  Array.from(
    { length: 25 },
    (_, index) => ({
      ...pending,

      id: (26 - index)
        .toString(16)
        .padStart(32, "0"),

      hostname:
        index === 0
          ? pending.hostname
          : `node-${26 - index}`,
    }),
  );

const lastFirstPageID =
  firstPageRecords[
    firstPageRecords.length - 1
  ]!.id;

const cursor =
  `${Date.parse(pending.created_at)}.${lastFirstPageID}`;

const firstPage: EnrollmentListResponse = {
  enrollments: firstPageRecords,
  next_cursor: cursor,
};

const older: Enrollment = {
  ...pending,

  id: "00000000000000000000000000000001",

  hostname: "older-host",
};

const secondPage: EnrollmentListResponse = {
  enrollments: [older],
  next_cursor: null,
};

const emptyPage: EnrollmentListResponse = {
  enrollments: [],
  next_cursor: null,
};

const clients: QueryClient[] = [];

function renderEnrollmentRoute(
  path = "/enrollments",
  cachedRecord?: Enrollment,
) {
  const client = new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
        gcTime: Infinity,
        staleTime: Infinity,
        refetchOnWindowFocus: false,
        refetchOnReconnect: false,
      },

      mutations: {
        retry: false,
      },
    },
  });

  clients.push(client);

    if (cachedRecord !== undefined) {
    client.setQueryData(
      [
        "enrollments",
        "detail",
        cachedRecord.id,
      ],
      cachedRecord,
    );
  }

  return render(
    <QueryClientProvider client={client}>
      <MemoryRouter initialEntries={[path]}>
        <Routes>
          <Route
            path="/enrollments"
            element={<EnrollmentsPage />}
          />

          <Route
            path="/enrollments/:enrollmentId"
            element={<EnrollmentDetailPage />}
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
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

describe("Enrollment queue", () => {
  it("defaults to pending enrollment requests", async () => {
    const request = vi
      .spyOn(api, "getEnrollments")
      .mockResolvedValue({
        enrollments: [pending],
        next_cursor: null,
      });

    renderEnrollmentRoute();

    expect(
      screen.getByRole("heading", {
        name: "Enrollments",
      }),
    ).toBeTruthy();

    expect(
      await screen.findByRole("link", {
        name: "test-host",
      }),
    ).toBeTruthy();

    expect(request).toHaveBeenCalledWith(
      {
        state: "pending",
        limit: 25,
      },
      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(
      screen.getByText(enrollmentID),
    ).toBeTruthy();

    expect(
      (
        screen.getByLabelText(
          "Enrollment state",
        ) as HTMLSelectElement
      ).value,
    ).toBe("pending");

    expect(
      (
        screen.getByRole("button", {
          name: "Previous",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);

    expect(
      (
        screen.getByRole("button", {
          name: "Next",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);
  });

  it("navigates forward and backward using API cursors", async () => {
    const request = vi
      .spyOn(api, "getEnrollments")
      .mockImplementation(async (query) =>
        query?.cursor === cursor
          ? secondPage
          : firstPage,
      );

    renderEnrollmentRoute();

    await screen.findByRole("link", {
      name: "test-host",
    });

    const nextButton =
      screen.getByRole("button", {
        name: "Next",
      }) as HTMLButtonElement;

    await waitFor(() => {
      expect(nextButton.disabled).toBe(false);
    });

    fireEvent.click(nextButton);

    expect(
      await screen.findByRole("link", {
        name: "older-host",
      }),
    ).toBeTruthy();

    expect(request).toHaveBeenCalledWith(
      {
        state: "pending",
        limit: 25,
        cursor,
      },
      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(
      screen.getByText(
        "Page 2 · 1 requests on this page",
      ),
    ).toBeTruthy();

    fireEvent.click(
      screen.getByRole("button", {
        name: "Previous",
      }),
    );

    expect(
      await screen.findByRole("link", {
        name: "test-host",
      }),
    ).toBeTruthy();

    expect(
      screen.getByText(
        "Page 1 · 25 requests on this page",
      ),
    ).toBeTruthy();
  });

  it("resets pagination when the state filter changes", async () => {
    const request = vi
      .spyOn(api, "getEnrollments")
      .mockImplementation(async (query) => {
        if (query?.state === "approved") {
          return {
            enrollments: [approved],
            next_cursor: null,
          };
        }

        if (query?.cursor === cursor) {
          return secondPage;
        }

        return firstPage;
      });

    renderEnrollmentRoute();

    await screen.findByRole("link", {
      name: "test-host",
    });

    const nextButton =
      screen.getByRole("button", {
        name: "Next",
      }) as HTMLButtonElement;

    await waitFor(() => {
      expect(nextButton.disabled).toBe(false);
    });

    fireEvent.click(nextButton);

    await screen.findByRole("link", {
      name: "older-host",
    });

    fireEvent.change(
      screen.getByLabelText("Enrollment state"),
      {
        target: {
          value: "approved",
        },
      },
    );

    await screen.findByRole("link", {
      name: "test-host",
    });

    expect(request).toHaveBeenLastCalledWith(
      {
        state: "approved",
        limit: 25,
      },
      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(
      screen.getByText(
        "Page 1 · 1 requests on this page",
      ),
    ).toBeTruthy();

    expect(
      screen.queryByRole("link", {
        name: "older-host",
      }),
    ).toBeNull();
  });

  it("omits the state parameter when all states are selected", async () => {
    const request = vi
      .spyOn(api, "getEnrollments")
      .mockResolvedValue(emptyPage);

    renderEnrollmentRoute();

    await screen.findByText(
      "No pending enrollment requests",
    );

    fireEvent.change(
      screen.getByLabelText("Enrollment state"),
      {
        target: {
          value: "all",
        },
      },
    );

    await screen.findByText(
      "No matching enrollment requests",
    );

    expect(request).toHaveBeenLastCalledWith(
      {
        limit: 25,
      },
      {
        signal: expect.any(AbortSignal),
      },
    );
  });

  it("displays an empty pending queue", async () => {
    vi.spyOn(api, "getEnrollments")
      .mockResolvedValue(emptyPage);

    renderEnrollmentRoute();

    expect(
      await screen.findByText(
        "No pending enrollment requests",
      ),
    ).toBeTruthy();
  });

  it("distinguishes request failures from empty results", async () => {
    vi.spyOn(api, "getEnrollments")
      .mockRejectedValue(
        new APIError(
          "network",
          "Unable to communicate with the appliance",
        ),
      );

    renderEnrollmentRoute();

    expect(
      await screen.findByText(
        "Enrollment information unavailable",
      ),
    ).toBeTruthy();

    expect(
      screen.queryByText(
        "No pending enrollment requests",
      ),
    ).toBeNull();
  });

  it("opens an enrollment detail from the queue", async () => {
    vi.spyOn(api, "getEnrollments")
      .mockResolvedValue({
        enrollments: [pending],
        next_cursor: null,
      });

    const request = vi
      .spyOn(api, "getEnrollment")
      .mockResolvedValue(pending);

    renderEnrollmentRoute();

    const link =
      await screen.findByRole("link", {
        name: "test-host",
      });

    fireEvent.click(link);

    expect(
      await screen.findByText(
        "Unverified agent metadata",
      ),
    ).toBeTruthy();

    expect(request).toHaveBeenCalledWith(
      enrollmentID,
      {
        signal: expect.any(AbortSignal),
      },
    );

    expect(
      screen.getByText(enrollmentID),
    ).toBeTruthy();
  });
});

describe("Enrollment details", () => {
  it("rejects invalid route identities without an API request", () => {
    const request = vi.spyOn(
      api,
      "getEnrollment",
    );

    renderEnrollmentRoute(
      "/enrollments/invalid-id",
    );

    expect(
      screen.getByText(
        "Invalid enrollment request ID",
      ),
    ).toBeTruthy();

    expect(request).not.toHaveBeenCalled();
  });

  it("shows pending requests without claiming registration", async () => {
    vi.spyOn(api, "getEnrollment")
      .mockResolvedValue(pending);

    renderEnrollmentRoute(
      `/enrollments/${enrollmentID}`,
    );

    expect(
      await screen.findByText(
        "Unverified agent metadata",
      ),
    ).toBeTruthy();

    expect(
      screen.getByText(
        "No administrator decision has been recorded.",
      ),
    ).toBeTruthy();

    expect(
      screen.getByText(
        "No device has been registered through this enrollment request.",
      ),
    ).toBeTruthy();
  });

  it("shows approval separately from completed registration", async () => {
    vi.spyOn(api, "getEnrollment")
      .mockResolvedValue(approved);

    renderEnrollmentRoute(
      `/enrollments/${enrollmentID}`,
    );

    expect(
      await screen.findByText(
        administratorID,
      ),
    ).toBeTruthy();

    expect(
      screen.getByText(
        "No device has been registered through this enrollment request.",
      ),
    ).toBeTruthy();

    expect(
      screen.queryByRole("link", {
        name: deviceID,
      }),
    ).toBeNull();
  });

  it("links a completed enrollment to its registered device identity", async () => {
    vi.spyOn(api, "getEnrollment")
      .mockResolvedValue(completed);

    renderEnrollmentRoute(
      `/enrollments/${enrollmentID}`,
    );

    const link =
      await screen.findByRole("link", {
        name: deviceID,
      });

    expect(
      link.getAttribute("href"),
    ).toBe(`/devices/${deviceID}`);

    expect(
      screen.getByText(administratorID),
    ).toBeTruthy();

    expect(
      screen.getByText(
        /The device identity is historical/,
      ),
    ).toBeTruthy();
  });

  it("retains recorded approval details after expiration", async () => {
    vi.spyOn(api, "getEnrollment")
      .mockResolvedValue({
        ...approved,
        state: "expired",
      });

    renderEnrollmentRoute(
      `/enrollments/${enrollmentID}`,
    );

    expect(
      await screen.findByText("Expired"),
    ).toBeTruthy();

    expect(
      screen.getByText(administratorID),
    ).toBeTruthy();

    expect(
      screen.getByText("Approved"),
    ).toBeTruthy();
  });

  it("renders an enrollment not-found state", async () => {
    vi.spyOn(api, "getEnrollment")
      .mockRejectedValue(
        new APIError(
          "http",
          "Management request failed",
          404,
        ),
      );

    renderEnrollmentRoute(
      `/enrollments/${enrollmentID}`,
    );

    expect(
      await screen.findByText(
        "Enrollment request not found",
      ),
    ).toBeTruthy();
  });

  it("refreshes authoritative enrollment state", async () => {
    const request = vi
      .spyOn(api, "getEnrollment")
      .mockResolvedValueOnce(approved)
      .mockResolvedValue(completed);

    renderEnrollmentRoute(
      `/enrollments/${enrollmentID}`,
    );

    await screen.findByText(
      administratorID,
    );

    const refreshButton =
      screen.getByRole("button", {
        name: "Refresh",
      }) as HTMLButtonElement;

    await waitFor(() => {
      expect(
        refreshButton.disabled,
      ).toBe(false);
    });

    fireEvent.click(refreshButton);

    expect(
      await screen.findByRole("link", {
        name: deviceID,
      }),
    ).toBeTruthy();

    expect(request).toHaveBeenCalledTimes(2);
  });
});
describe("Enrollment detail freshness", () => {
  it("requires a fresh appliance response even with a fresh cached record", async () => {
    let resolveRead!:
      (record: Enrollment) => void;

    const request = vi.spyOn(
      api,
      "getEnrollment",
    ).mockImplementation(
      () =>
        new Promise<Enrollment>((resolve) => {
          resolveRead = resolve;
        }),
    );

    const approve = vi.spyOn(
      api,
      "approveEnrollment",
    );

    const reject = vi.spyOn(
      api,
      "rejectEnrollment",
    );

    renderEnrollmentRoute(
      `/enrollments/${enrollmentID}`,
      pending,
    );

    // Cached metadata may be displayed while
    // the first authoritative read is pending.
    expect(
      screen.getByText(enrollmentID),
    ).toBeTruthy();

    expect(
      (
        screen.getByRole("button", {
          name: "Approve",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);

    expect(
      (
        screen.getByRole("button", {
          name: "Reject",
        }) as HTMLButtonElement
      ).disabled,
    ).toBe(true);

    await waitFor(() => {
      expect(request).toHaveBeenCalledOnce();
    });

    // The appliance now reports that another
    // administrator has already approved it.
    await act(async () => {
      resolveRead(approved);
    });

    await waitFor(() => {
      expect(
        screen.getByText(administratorID),
      ).toBeTruthy();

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

    expect(approve).not.toHaveBeenCalled();
    expect(reject).not.toHaveBeenCalled();
  });
});
describe("Enrollment metadata isolation", () => {
  const untrusted: Enrollment = {
    ...pending,
    hostname: "host\u202Ename",
    os: "خادم",
    architecture: "amd\u200B64",
    agent_version: "0.1\u2066.0\u2069",
  };

  function assertIsolatedMetadata() {
    for (const value of [
      String.raw`host\u{202E}name`,
      "خادم",
      String.raw`amd\u{200B}64`,
      String.raw`0.1\u{2066}.0\u{2069}`,
    ]) {
      const element = screen.getByText(value);

      expect(
        element.tagName.toLowerCase(),
      ).toBe("bdi");

      expect(
        element.getAttribute("dir"),
      ).toBe("auto");
    }

    expect(
      screen.getByText(enrollmentID)
        .getAttribute("dir"),
    ).toBe("ltr");
  }

  it("isolates untrusted metadata in the enrollment queue", async () => {
    vi.spyOn(api, "getEnrollments")
      .mockResolvedValue({
        enrollments: [untrusted],
        next_cursor: null,
      });

    renderEnrollmentRoute();

    await screen.findByText(
      String.raw`host\u{202E}name`,
    );

    assertIsolatedMetadata();

    expect(
      screen.getByRole("link", {
        name: String.raw`host\u{202E}name`,
      }).getAttribute("href"),
    ).toBe(
      `/enrollments/${enrollmentID}`,
    );
  });

  it("isolates untrusted metadata in enrollment details", async () => {
    vi.spyOn(api, "getEnrollment")
      .mockResolvedValue(untrusted);

    renderEnrollmentRoute(
      `/enrollments/${enrollmentID}`,
    );

    await screen.findByText(
      String.raw`host\u{202E}name`,
    );

    assertIsolatedMetadata();

    expect(
      screen.getByText(
        "Unverified agent metadata",
      ),
    ).toBeTruthy();
  });
});