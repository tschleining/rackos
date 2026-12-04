import {
  describe,
  expect,
  it,
  vi,
} from "vitest";

import {
  RackOSAPIClient,
  isDiscoveryNetwork,
  isDiscoveryJobDetail,
  isDiscoveryJobList,

  type DiscoveryJob,
  type DiscoveryJobDetail,
} from "@rackos/api-client";

const path = "/api/v1/discovery/jobs";

const id =
  "00000000-0000-4000-8000-000000000001";

const running: DiscoveryJob = {
  id,
  network: "192.168.254.10/32",
  state: "running",
  started_at: "2026-12-03T12:00:00Z",
  completed_at: null,
  failure_reason: "",
};

const completed: DiscoveryJobDetail = {
  ...running,
  state: "completed",
  completed_at: "2026-12-03T12:00:01Z",

  result: {
    network: running.network,
    started_at: running.started_at,
    completed_at: "2026-12-03T12:00:01Z",

    hosts: [
      {
        address: "192.168.254.10",
        observed: true,

        ports: [
          { port: 22, state: "refused" },
          { port: 80, state: "refused" },
          { port: 443, state: "open" },
          { port: 445, state: "refused" },
          { port: 3389, state: "refused" },
          { port: 8006, state: "refused" },
        ],
      },
    ],
  },
};

function jsonResponse(
  body: unknown,
  status = 200,
): Response {
  return new Response(
    JSON.stringify(body),
    {
      status,
      headers: {
        "Content-Type": "application/json",
      },
    },
  );
}

function createClient() {
  const fetcher = vi.fn<typeof fetch>();
  const unauthorized = vi.fn();

  const api = new RackOSAPIClient({
    fetch: fetcher,
    captureManagementUnauthorized:
      () => unauthorized,
  });

  return { api, fetcher, unauthorized };
}

describe("Discovery validation", () => {
  it("accepts canonical private IPv4 networks", () => {
    for (const network of [
      "10.0.0.0/24",
      "172.16.0.0/24",
      "192.168.1.0/24",
      "192.168.1.10/31",
      "192.168.1.10/32",
    ]) {
      expect(
        isDiscoveryNetwork(network),
      ).toBe(true);
    }
  });

  it("rejects unsupported networks", () => {
    for (const network of [
      "192.168.1.10/24",
      "192.168.0.0/23",
      "192.168.001.0/24",
      "192.168.1.0/024",
      "8.8.8.0/24",
      "127.0.0.0/24",
      "169.254.0.0/24",
      "0.0.0.0/0",
      "::1/128",
      "localhost",
    ]) {
      expect(
        isDiscoveryNetwork(network),
      ).toBe(false);
    }
  });

  it("accepts a complete discovery snapshot", () => {
    expect(
      isDiscoveryJobDetail(completed),
    ).toBe(true);
  });

  it("rejects inconsistent job state", () => {
    expect(
      isDiscoveryJobDetail({
        ...running,
        result: completed.result,
      }),
    ).toBe(false);

    expect(
      isDiscoveryJobDetail({
        ...completed,
        result: null,
      }),
    ).toBe(false);
  });

  it("rejects malformed host observations", () => {
    const result = completed.result!;
    const host = result.hosts[0]!;

    for (const change of [
      { address: "192.168.254.11" },
      { observed: false },
      { ports: [] },
      {
        ports: [
          { port: 1234, state: "open" },
        ],
      },
      {
        ports: [
          { port: 22, state: "unexpected" },
        ],
      },
    ]) {
      expect(
        isDiscoveryJobDetail({
          ...completed,
          result: {
            ...result,
            hosts: [
              { ...host, ...change },
            ],
          },
        }),
      ).toBe(false);
    }
  });

  it("rejects duplicate and concurrent running jobs", () => {
    expect(
      isDiscoveryJobList({
        jobs: [running],
        total: 1,
      }),
    ).toBe(true);

    expect(
      isDiscoveryJobList({
        jobs: [running, running],
        total: 2,
      }),
    ).toBe(false);

    expect(
      isDiscoveryJobList({
        jobs: [
          running,
          {
            ...running,
            id: "00000000-0000-4000-8000-000000000002",
          },
        ],
        total: 2,
      }),
    ).toBe(false);
  });
});

describe("Discovery API client", () => {
  it("retrieves authenticated job results", async () => {
    const { api, fetcher } = createClient();

    fetcher.mockResolvedValueOnce(
      jsonResponse(completed),
    );

    expect(
      await api.getDiscoveryJob(id),
    ).toEqual(completed);

    expect(fetcher).toHaveBeenCalledWith(
      `${path}/${id}`,
      expect.objectContaining({
        method: "GET",
        credentials: "same-origin",
        cache: "no-store",
        redirect: "error",
      }),
    );
  });

  it("starts discovery with CSRF protection", async () => {
    const { api, fetcher } = createClient();

    fetcher.mockResolvedValueOnce(
      jsonResponse(running, 202),
    );

    expect(
      await api.startDiscovery(
        running.network,
      ),
    ).toEqual(running);

    expect(fetcher).toHaveBeenCalledWith(
      path,
      expect.objectContaining({
        method: "POST",
        credentials: "same-origin",
        body: JSON.stringify({
          network: running.network,
        }),
        headers: expect.objectContaining({
          "X-RackOS-CSRF": "1",
          "Content-Type": "application/json",
        }),
      }),
    );
  });

  it("requests cancellation explicitly", async () => {
    const { api, fetcher } = createClient();

    fetcher.mockResolvedValueOnce(
      jsonResponse(
        { status: "cancellation_requested" },
        202,
      ),
    );

    await expect(
      api.cancelDiscovery(id),
    ).resolves.toEqual({
      status: "cancellation_requested",
    });

    expect(fetcher).toHaveBeenCalledWith(
      `${path}/${id}/cancel`,
      expect.objectContaining({
        method: "POST",
        body: "{}",
        headers: expect.objectContaining({
          "X-RackOS-CSRF": "1",
        }),
      }),
    );
  });

  it("rejects invalid networks before sending requests", async () => {
    const { api, fetcher } = createClient();

    await expect(
      api.startDiscovery("8.8.8.0/24"),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it("rejects a mismatched response identity", async () => {
    const { api, fetcher } = createClient();

    fetcher.mockResolvedValueOnce(
      jsonResponse({
        ...completed,
        id: "00000000-0000-4000-8000-000000000002",
      }),
    );

    await expect(
      api.getDiscoveryJob(id),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("does not replay failed mutations", async () => {
    const { api, fetcher } = createClient();

    fetcher.mockRejectedValueOnce(
      new Error("Synthetic network failure"),
    );

    await expect(
      api.startDiscovery(running.network),
    ).rejects.toMatchObject({
      kind: "network",
    });

    expect(fetcher).toHaveBeenCalledTimes(1);
  });

  it("notifies the authentication boundary on 401", async () => {
    const {
      api,
      fetcher,
      unauthorized,
    } = createClient();

    fetcher.mockResolvedValueOnce(
      jsonResponse(
        { error: "authentication required" },
        401,
      ),
    );

    await expect(
      api.listDiscoveryJobs(),
    ).rejects.toMatchObject({
      status: 401,
    });

    expect(unauthorized).toHaveBeenCalledTimes(1);
  });
});