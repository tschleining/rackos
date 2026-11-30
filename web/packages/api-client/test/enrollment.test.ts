import {
  afterEach,
  describe,
  expect,
  it,
  vi,
} from "vitest";

import {
  RackOSAPIClient,
  isEnrollmentID,
  type Enrollment,
  type EnrollmentListResponse,
  type EnrollmentQuery,
} from "@rackos/api-client";

const enrollmentID =
  "00000000000000000000000000000002";

const olderEnrollmentID =
  "00000000000000000000000000000001";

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

const older: Enrollment = {
  ...pending,
  id: olderEnrollmentID,
};

const approved: Enrollment = {
  ...pending,
  state: "approved",
  decision_by: administratorID,
  decision_at: "2026-11-29T12:05:00Z",
};

const rejected: Enrollment = {
  ...approved,
  state: "rejected",
};

const completed: Enrollment = {
  ...approved,
  state: "completed",
  completed_device_id: deviceID,
  completed_at: "2026-11-29T12:06:00Z",
};

const cursor =
  `${Date.parse(pending.created_at)}.${enrollmentID}`;

const listPath = "/api/v1/enrollments";
const itemPath = `${listPath}/${enrollmentID}`;

function jsonResponse(
  body: unknown,
  status = 200,
): Response {
  return new Response(
    JSON.stringify(body),
    {
      status,
      headers: {
        "Content-Type": "application/json; charset=utf-8",
      },
    },
  );
}

function createTestClient() {
  const fetcher = vi.fn<typeof fetch>();

  const unauthorized = vi.fn();

  const captureUnauthorized = vi.fn(
    () => unauthorized,
  );

  const api = new RackOSAPIClient({
    fetch: fetcher,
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

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

describe("Enrollment API contracts", () => {
  it("validates canonical enrollment identities", () => {
    expect(isEnrollmentID(enrollmentID)).toBe(true);

    for (const invalid of [
      "",
      "invalid",
      "a".repeat(31),
      "a".repeat(33),
      "A".repeat(32),
      `${enrollmentID}\n`,
      `${enrollmentID}/approve`,
      deviceID,
    ]) {
      expect(isEnrollmentID(invalid)).toBe(false);
    }
  });

  it.each([
    pending,
    approved,
    rejected,
    completed,
    {
      ...pending,
      state: "expired",
    },
    {
      ...approved,
      state: "expired",
    },
  ])("accepts a valid $state enrollment", async (record) => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(record),
    );

    await expect(
      api.getEnrollment(enrollmentID),
    ).resolves.toEqual(record);
  });

  it.each([
    {
      ...pending,
      state: "unknown",
    },
    {
      ...pending,
      hostname: "",
    },
    {
      ...pending,
      hostname: "invalid\nhostname",
    },
    {
      ...pending,
      hostname: "a".repeat(256),
    },
    {
      ...pending,
      os: "é".repeat(33),
    },
    {
      ...pending,
      created_at: "2026-02-30T12:00:00Z",
    },
    {
      ...pending,
      expires_at: "2026-11-29T11:00:00Z",
    },
    {
      ...pending,
      expires_at: "2026-11-30T13:00:00Z",
    },
    {
      ...pending,
      state: "approved",
    },
    {
      ...pending,
      decision_by: administratorID,
    },
    {
      ...approved,
      decision_by: "invalid",
    },
    {
      ...approved,
      decision_at: null,
    },
    {
      ...approved,
      decision_at: "2026-11-29T11:59:59Z",
    },
    {
      ...approved,
      decision_at: approved.expires_at,
    },
    {
      ...approved,
      completed_device_id: deviceID,
    },
    {
      ...approved,
      state: "completed",
    },
    {
      ...completed,
      completed_at: "2026-11-29T12:01:00Z",
    },
    {
      ...completed,
      completed_at: completed.expires_at,
    },
    {
      ...completed,
      completed_device_id: "invalid",
    },
    {
      ...pending,
      invitation_id: "unexpected-invitation",
    },
    {
      ...pending,
      pending_token: "unexpected-secret",
    },
    {
      ...pending,
      agent_token: "unexpected-secret",
    },
    {
      ...pending,
      token_hash: "unexpected-hash",
    },
    {
      ...pending,
      id: olderEnrollmentID,
    },
  ])("rejects invalid enrollment records %#", async (record) => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(record),
    );

    await expect(
      api.getEnrollment(enrollmentID),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });
});

describe("Enrollment listing and retrieval", () => {
  it("retrieves enrollments with secure management options", async () => {
    const { api, fetcher } = createTestClient();

    const page: EnrollmentListResponse = {
      enrollments: [pending],
      next_cursor: null,
    };

    fetcher.mockResolvedValue(
      jsonResponse(page),
    );

    await expect(
      api.getEnrollments(),
    ).resolves.toEqual(page);

    expect(fetcher).toHaveBeenCalledWith(
      listPath,
      expect.objectContaining({
        method: "GET",
        mode: "same-origin",
        credentials: "same-origin",
        cache: "no-store",
        redirect: "error",
        headers: {
          Accept: "application/json",
        },
        signal: expect.any(AbortSignal),
      }),
    );
  });

  it("retrieves individual enrollment information", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(pending),
    );

    await expect(
      api.getEnrollment(enrollmentID),
    ).resolves.toEqual(pending);

    expect(fetcher).toHaveBeenCalledWith(
      itemPath,
      expect.objectContaining({
        method: "GET",
        credentials: "same-origin",
      }),
    );
  });

  it("preserves filters across paginated requests", async () => {
    const { api, fetcher } = createTestClient();

    const firstPage: EnrollmentListResponse = {
      enrollments: [pending],
      next_cursor: cursor,
    };

    const secondPage: EnrollmentListResponse = {
      enrollments: [older],
      next_cursor: null,
    };

    fetcher.mockResolvedValueOnce(
      jsonResponse(firstPage),
    );

    fetcher.mockResolvedValueOnce(
      jsonResponse(secondPage),
    );

    const query: EnrollmentQuery = {
      state: "pending",
      limit: 1,
    };

    const first = await api.getEnrollments(query);

    expect(first).toEqual(firstPage);
    expect(first.next_cursor).toBe(cursor);

    const second = await api.getEnrollments({
      ...query,
      cursor: first.next_cursor!,
    });

    expect(second).toEqual(secondPage);

    expect(fetcher).toHaveBeenNthCalledWith(
      1,
      `${listPath}?state=pending&limit=1`,
      expect.any(Object),
    );

    expect(fetcher).toHaveBeenNthCalledWith(
      2,
      `${listPath}?state=pending&limit=1&cursor=${cursor}`,
      expect.any(Object),
    );
  });

  it("accepts an empty enrollment collection", async () => {
    const { api, fetcher } = createTestClient();

    const page: EnrollmentListResponse = {
      enrollments: [],
      next_cursor: null,
    };

    fetcher.mockResolvedValue(
      jsonResponse(page),
    );

    await expect(
      api.getEnrollments({
        state: "completed",
      }),
    ).resolves.toEqual(page);
  });

  it.each([
    { limit: 0 },
    { limit: -1 },
    { limit: 101 },
    { limit: 1.5 },
    { limit: Number.NaN },
    { limit: Number.POSITIVE_INFINITY },
    { cursor: "" },
    { cursor: "invalid" },
    { cursor: `0.${enrollmentID}` },
    { cursor: `01.${enrollmentID}` },
    { cursor: `9223372036854775808.${enrollmentID}` },
    { cursor: `${cursor}\n` },
    { cursor: `${cursor}&limit=100` },
    { state: "unknown" },
  ])("rejects invalid enrollment queries %#", async (query) => {
    const { api, fetcher } = createTestClient();

    await expect(
      api.getEnrollments(query as EnrollmentQuery),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it.each([
    {
      enrollments: null,
      next_cursor: null,
    },
    {
      enrollments: [],
    },
    {
      enrollments: [],
      next_cursor: cursor,
    },
    {
      enrollments: [pending, pending],
      next_cursor: null,
    },
    {
      enrollments: [older, pending],
      next_cursor: null,
    },
    {
      enrollments: [pending],
      next_cursor: "invalid",
    },
    {
      enrollments: [pending],
      next_cursor: null,
      unexpected: "internal-information",
    },
  ])("rejects malformed enrollment pages %#", async (page) => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(page),
    );

    await expect(
      api.getEnrollments(),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects pages exceeding the requested limit", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({
        enrollments: [pending, older],
        next_cursor: null,
      }),
    );

    await expect(
      api.getEnrollments({ limit: 1 }),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects records outside the requested state", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({
        enrollments: [approved],
        next_cursor: null,
      }),
    );

    await expect(
      api.getEnrollments({ state: "pending" }),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects an inconsistent continuation cursor", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({
        enrollments: [older],
        next_cursor: cursor,
      }),
    );

    await expect(
      api.getEnrollments({ limit: 1 }),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects repeated records across a cursor boundary", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({
        enrollments: [pending],
        next_cursor: null,
      }),
    );

    await expect(
      api.getEnrollments({
        limit: 1,
        cursor,
      }),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });
});

describe("Enrollment decisions", () => {
  it.each([
    {
      action: "approve",
      result: approved,
    },
    {
      action: "reject",
      result: rejected,
    },
  ] as const)(
    "sends a secure $action mutation",
    async ({ action, result }) => {
      const { api, fetcher } = createTestClient();

      fetcher.mockResolvedValue(
        jsonResponse(result),
      );

      const operation =
        action === "approve"
          ? api.approveEnrollment(enrollmentID)
          : api.rejectEnrollment(enrollmentID);

      await expect(operation).resolves.toEqual(result);

      expect(fetcher).toHaveBeenCalledOnce();

      expect(fetcher).toHaveBeenCalledWith(
        `${itemPath}/${action}`,
        expect.objectContaining({
          method: "POST",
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
    },
  );

  it("rejects invalid IDs before making a request", async () => {
    const { api, fetcher } = createTestClient();

    await expect(
      api.getEnrollment("../devices"),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    await expect(
      api.approveEnrollment("invalid"),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    await expect(
      api.rejectEnrollment("invalid"),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it("requires the correct decision state in the response", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValueOnce(
      jsonResponse(rejected),
    );

    fetcher.mockResolvedValueOnce(
      jsonResponse(approved),
    );

    await expect(
      api.approveEnrollment(enrollmentID),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });

    await expect(
      api.rejectEnrollment(enrollmentID),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects a decision for a different request", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({
        ...approved,
        id: olderEnrollmentID,
      }),
    );

    await expect(
      api.approveEnrollment(enrollmentID),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it.each([
    400,
    401,
    403,
    404,
    409,
    500,
    503,
  ])("preserves decision HTTP status %i", async (status) => {
    const {
      api,
      fetcher,
      unauthorized,
      captureUnauthorized,
    } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(
        {
          error: "private-enrollment-diagnostic",
        },
        status,
      ),
    );

    await expect(
      api.approveEnrollment(enrollmentID),
    ).rejects.toMatchObject({
      kind: "http",
      status,
      serverMessage: null,
    });

    expect(fetcher).toHaveBeenCalledOnce();
    expect(captureUnauthorized).toHaveBeenCalledOnce();

    expect(unauthorized).toHaveBeenCalledTimes(
      status === 401 ? 1 : 0,
    );
  });

  it("does not retry a failed enrollment mutation", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockRejectedValue(
      new TypeError("private-network-diagnostic"),
    );

    await expect(
      api.approveEnrollment(enrollmentID),
    ).rejects.toMatchObject({
      kind: "network",
    });

    expect(fetcher).toHaveBeenCalledOnce();
  });
});

describe("Enrollment authentication and cancellation", () => {
  it("notifies session management on read authorization failure", async () => {
    const {
      api,
      fetcher,
      unauthorized,
    } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(
        { error: "authentication required" },
        401,
      ),
    );

    await expect(
      api.getEnrollments(),
    ).rejects.toMatchObject({
      kind: "http",
      status: 401,
    });

    expect(unauthorized).toHaveBeenCalledOnce();
  });

  it("rejects enrollment requests over plaintext browser origins", async () => {
    vi.stubGlobal("window", {
      location: {
        protocol: "http:",
      },
    });

    const { api, fetcher } = createTestClient();

    await expect(
      api.getEnrollments(),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    await expect(
      api.approveEnrollment(enrollmentID),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it("honors cancellation before sending enrollment requests", async () => {
    const { api, fetcher } = createTestClient();

    const controller = new AbortController();
    controller.abort();

    await expect(
      api.getEnrollments(
        {},
        { signal: controller.signal },
      ),
    ).rejects.toMatchObject({
      kind: "cancelled",
    });

    await expect(
      api.rejectEnrollment(
        enrollmentID,
        { signal: controller.signal },
      ),
    ).rejects.toMatchObject({
      kind: "cancelled",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it("cancels an in-flight enrollment mutation", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockImplementation(
      (_input, init) =>
        new Promise<Response>((_resolve, reject) => {
          init?.signal?.addEventListener(
            "abort",
            () => reject(new Error("aborted")),
            { once: true },
          );
        }),
    );

    const controller = new AbortController();

    const operation = api.approveEnrollment(
      enrollmentID,
      { signal: controller.signal },
    );

    controller.abort();

    await expect(operation).rejects.toMatchObject({
      kind: "cancelled",
    });

    expect(fetcher).toHaveBeenCalledOnce();
  });
});
describe("Enrollment metadata validation", () => {
  it.each([
    " leading-space",
    "trailing-space ",
    "   ",
    "\u00A0hostname",
    "hostname\u2003",
    "host\u0000name",
    "host\u0085name",
    "host\uD800name",
    "host\uDC00name",
  ])("rejects malformed metadata %#", async (hostname) => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({
        ...pending,
        hostname,
      }),
    );

    await expect(
      api.getEnrollment(enrollmentID),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it.each([
    "普通话-host",
    "خادم",
    "שרת",
    "café",
    "node-😀",
    "host with spaces",
    "host\u202Ename",
    "\uFEFFhostname",
    "é".repeat(127),
  ])("preserves supported Unicode metadata %#", async (hostname) => {
    const { api, fetcher } = createTestClient();

    const record = {
      ...pending,
      hostname,
    };

    fetcher.mockResolvedValue(
      jsonResponse(record),
    );

    await expect(
      api.getEnrollment(enrollmentID),
    ).resolves.toEqual(record);
  });

  it("rejects a malformed record in an enrollment page", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({
        enrollments: [
          {
            ...pending,
            agent_version: " version",
          },
        ],
        next_cursor: null,
      }),
    );

    await expect(
      api.getEnrollments(),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("enforces metadata limits in UTF-8 bytes", async () => {
    const { api, fetcher } = createTestClient();

    const valid = {
      ...pending,
      os: "😀".repeat(16),
    };

    fetcher.mockResolvedValueOnce(
      jsonResponse(valid),
    );

    fetcher.mockResolvedValueOnce(
      jsonResponse({
        ...valid,
        os: "😀".repeat(17),
      }),
    );

    await expect(
      api.getEnrollment(enrollmentID),
    ).resolves.toEqual(valid);

    await expect(
      api.getEnrollment(enrollmentID),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });
});