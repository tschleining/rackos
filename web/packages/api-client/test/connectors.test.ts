import {
  describe,
  expect,
  it,
  vi,
} from "vitest";

import {
  RackOSAPIClient,
  isConnectorConfig,
  isConnectorRevision,
  isConnectorCredentialRequest,
  isConnectorConfiguration,
  isConnectorObservation,
  isConnectorHistoryResponse,

  type ConnectorConfig,
  type ConnectorConfiguration,
  type ConnectorCredentialRequest,
  type ConnectorObservation,
  type ConnectorCollection,
  type ConnectorResource,
} from "@rackos/api-client";

const id =
  "e2a104d8-9c72-4b31-8fa2-63001b24c9e8";

const otherID =
  "00000000-0000-4000-8000-000000000001";

const collectionPath = "/api/v1/connectors";
const detailPath = `${collectionPath}/${id}`;

const config: ConnectorConfig = {
  name: "Proxmox Homelab",
  type: "proxmox",
  address: "192.168.1.10",
  port: 8006,
  server_name: "pve.home.arpa",
  interval_seconds: 60,
  timeout_seconds: 15,
};

const created: ConnectorConfiguration = {
  ...config,
  id,
  revision: "1",
  enabled: false,
  credentials_provisioned: false,
  credential_generation: "0",
  created_at: "2026-12-02T12:00:00Z",
  updated_at: "2026-12-02T12:00:00Z",
};

const provisioned: ConnectorConfiguration = {
  ...created,
  revision: "2",
  credentials_provisioned: true,
  credential_generation: "1",
};

const enabled: ConnectorConfiguration = {
  ...provisioned,
  revision: "3",
  enabled: true,
};

const credentialRequest: ConnectorCredentialRequest = {
  ...config,
  expected_revision: "1",
  token_id: "rackos@pve!monitoring",
  token_secret: "9f36b1c2-7a84-4d59-b321-8e6c02f147ad",
  trust_mode: "system",
  ca_bundle: "",
};

const collection: ConnectorCollection = {
  connector_id: id,
  revision: "3",
  sequence: "9007199254740993",
  started_at: "2026-12-02T12:01:00Z",
  completed_at: "2026-12-02T12:01:00.050Z",
  duration_millis: 50,
  classification: "success",
  resource_count: 1,
};

const resource: ConnectorResource = {
  kind: "node",
  external_id: "pve01",
  name: "pve01",
  state: "online",
  node_id: "",
  shared_storage: null,

  measurements: {
    cpu_utilization: 0.25,
    cpu_count: "8",
    memory_used_bytes: "8589934592",
    memory_total_bytes: "17179869184",
    disk_used_bytes: null,
    disk_total_bytes: null,
    uptime_seconds: "3600",
  },
};

const observation: ConnectorObservation = {
  ...enabled,
  availability: "available",
  freshness: "fresh",

  latest_collection: collection,

  snapshot: {
    collection,
    resources: [resource],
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

function createTestClient() {
  const fetcher = vi.fn<typeof fetch>();
  const unauthorized = vi.fn();

  const api = new RackOSAPIClient({
    fetch: fetcher,
    authenticatedManagement: false,

    captureManagementUnauthorized:
      () => unauthorized,
  });

  return {
    api,
    fetcher,
    unauthorized,
  };
}

describe("Connector validation", () => {
  it("accepts valid configuration and revisions", () => {
    expect(isConnectorConfig(config)).toBe(true);

    expect(
      isConnectorConfig({
        ...config,
        server_name: "",
        timeout_seconds: 30,
        interval_seconds: 60,
      }),
    ).toBe(true);

    expect(
      isConnectorRevision("9223372036854775807"),
    ).toBe(true);

    for (const revision of [
      "0",
      "01",
      "-1",
      "9223372036854775808",
      "1.0",
      1,
    ]) {
      expect(
        isConnectorRevision(revision),
      ).toBe(false);
    }
  });

  it("rejects invalid configuration", () => {
    for (const change of [
      { type: "unknown" },
      { address: "8.8.8.8" },
      { address: "192.168.001.10" },
      { port: 0 },
      { port: 65536 },
      { server_name: "PVE.home.arpa" },
      { interval_seconds: 29 },
      { interval_seconds: 30, timeout_seconds: 30 },
      { enabled: true },
    ]) {
      expect(
        isConnectorConfig({
          ...config,
          ...change,
        }),
      ).toBe(false);
    }
  });

  it("validates credential request structure", () => {
    expect(
      isConnectorCredentialRequest(credentialRequest),
    ).toBe(true);

    for (const change of [
      { token_id: "invalid" },
      { token_secret: "invalid" },
      {
        token_secret:
          "00000000-0000-0000-0000-000000000000",
      },
      { trust_mode: "insecure" },
      { ca_bundle: "unexpected" },
      { trust_mode: "custom" },
      { insecure_skip_verify: true },
    ]) {
      expect(
        isConnectorCredentialRequest({
          ...credentialRequest,
          ...change,
        }),
      ).toBe(false);
    }
  });

  it("rejects inconsistent or secret-bearing configuration", () => {
    expect(
      isConnectorConfiguration(created),
    ).toBe(true);

    expect(
      isConnectorConfiguration(enabled),
    ).toBe(true);

    for (const change of [
      { enabled: true },
      { credentials_provisioned: true },
      { token_secret: "unexpected" },
      { ca_bundle: "" },
      { credential_generation: "-1" },
    ]) {
      expect(
        isConnectorConfiguration({
          ...created,
          ...change,
        }),
      ).toBe(false);
    }
  });

  it("validates snapshots and observation consistency", () => {
    expect(
      isConnectorObservation(observation),
    ).toBe(true);

    expect(
      isConnectorObservation({
        ...observation,
        freshness: "stale",
      }),
    ).toBe(true);

    expect(
      isConnectorObservation({
        ...observation,
        availability: "unknown",
      }),
    ).toBe(false);

    expect(
      isConnectorObservation({
        ...observation,
        snapshot: null,
        freshness: "none",
      }),
    ).toBe(false);

    expect(
      isConnectorObservation({
        ...observation,
        snapshot: {
          collection,
          resources: [resource, resource],
        },
      }),
    ).toBe(false);
  });

  it("preserves exact history sequence ordering", () => {
    const older = {
      ...collection,
      sequence: "9007199254740992",
    };

    expect(
      isConnectorHistoryResponse(
        { results: [collection, older] },
        id,
      ),
    ).toBe(true);

    expect(
      isConnectorHistoryResponse(
        { results: [older, collection] },
        id,
      ),
    ).toBe(false);

    expect(
      isConnectorHistoryResponse(
        { results: [collection, collection] },
        id,
      ),
    ).toBe(false);

    expect(
      isConnectorHistoryResponse(
        { results: [collection] },
        otherID,
      ),
    ).toBe(false);
  });
});

describe("Connector API reads", () => {
  it("retrieves the authenticated connector inventory", async () => {
    const { api, fetcher } = createTestClient();

    const response = {
      connectors: [created],
      total: 1,
    };

    fetcher.mockResolvedValue(
      jsonResponse(response),
    );

    await expect(
      api.listConnectors(),
    ).resolves.toEqual(response);

    expect(fetcher).toHaveBeenCalledWith(
      collectionPath,
      expect.objectContaining({
        method: "GET",
        credentials: "same-origin",
        cache: "no-store",
        redirect: "error",
        headers: {
          Accept: "application/json",
        },
      }),
    );
  });

  it("retrieves observations and bounded history", async () => {
    const { api, fetcher } = createTestClient();

    fetcher
      .mockResolvedValueOnce(
        jsonResponse(observation),
      )
      .mockResolvedValueOnce(
        jsonResponse({
          results: [collection],
        }),
      );

    await expect(
      api.getConnector(id),
    ).resolves.toEqual(observation);

    await expect(
      api.getConnectorHistory(id),
    ).resolves.toEqual({
      results: [collection],
    });

    expect(fetcher.mock.calls[0]?.[0])
      .toBe(detailPath);

    expect(fetcher.mock.calls[1]?.[0])
      .toBe(`${detailPath}/history`);
  });

  it("rejects an unrelated connector identity", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(observation),
    );

    await expect(
      api.getConnector(otherID),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects invalid resource IDs before sending a request", async () => {
    const { api, fetcher } = createTestClient();

    await expect(
      api.getConnector("../invalid"),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });

  it("notifies the authenticated session observer on 401", async () => {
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
      api.listConnectors(),
    ).rejects.toMatchObject({
      kind: "http",
      status: 401,
    });

    expect(unauthorized).toHaveBeenCalledOnce();
  });
});

describe("Connector API mutations", () => {
  it("creates a disabled connector", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(created, 201),
    );

    await expect(
      api.createConnector(config),
    ).resolves.toEqual(created);

    expect(fetcher).toHaveBeenCalledWith(
      collectionPath,

      expect.objectContaining({
        method: "POST",
        credentials: "same-origin",

        body: JSON.stringify(config),

        headers: expect.objectContaining({
          "Content-Type": "application/json",
          "X-RackOS-CSRF": "1",
        }),
      }),
    );
  });

  it("replaces configuration with an expected revision", async () => {
    const { api, fetcher } = createTestClient();

    const request = {
      ...config,
      name: "Updated Proxmox",
      expected_revision: "1",
    };

    const updated = {
      ...created,
      name: request.name,
      revision: "2",
    };

    fetcher.mockResolvedValue(
      jsonResponse(updated),
    );

    await expect(
      api.updateConnector(id, request),
    ).resolves.toEqual(updated);

    expect(fetcher).toHaveBeenCalledWith(
      detailPath,

      expect.objectContaining({
        method: "PUT",
        body: JSON.stringify(request),
      }),
    );
  });

  it("provisions credentials without returning secrets", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(provisioned),
    );

    await expect(
      api.replaceConnectorCredentials(
        id,
        credentialRequest,
      ),
    ).resolves.toEqual(provisioned);

    expect(fetcher).toHaveBeenCalledWith(
      `${detailPath}/credentials`,

      expect.objectContaining({
        method: "PUT",

        body: JSON.stringify(
          credentialRequest,
        ),

        headers: expect.objectContaining({
          "X-RackOS-CSRF": "1",
        }),
      }),
    );
  });

  it("enables and disables collection", async () => {
    const { api, fetcher } = createTestClient();

    const disabled = {
      ...enabled,
      revision: "4",
      enabled: false,
    };

    fetcher
      .mockResolvedValueOnce(
        jsonResponse(enabled),
      )
      .mockResolvedValueOnce(
        jsonResponse(disabled),
      );

    await expect(
      api.enableConnector(id, "2"),
    ).resolves.toEqual(enabled);

    await expect(
      api.disableConnector(id, "3"),
    ).resolves.toEqual(disabled);

    expect(fetcher.mock.calls[0]?.[0])
      .toBe(`${detailPath}/enable`);

    expect(fetcher.mock.calls[1]?.[0])
      .toBe(`${detailPath}/disable`);

    expect(fetcher.mock.calls[0]?.[1]?.body)
      .toBe('{"expected_revision":"2"}');

    expect(fetcher.mock.calls[1]?.[1]?.body)
      .toBe('{"expected_revision":"3"}');
  });

  it("removes credentials and preserves generation", async () => {
    const { api, fetcher } = createTestClient();

    const removed = {
      ...provisioned,
      revision: "3",
      credentials_provisioned: false,
    };

    fetcher.mockResolvedValue(
      jsonResponse(removed),
    );

    await expect(
      api.removeConnectorCredentials(id, "2"),
    ).resolves.toEqual(removed);

    expect(fetcher).toHaveBeenCalledWith(
      `${detailPath}/credentials?expected_revision=2`,

      expect.objectContaining({
        method: "DELETE",

        headers: expect.objectContaining({
          "X-RackOS-CSRF": "1",
        }),
      }),
    );

    expect(
      fetcher.mock.calls[0]?.[1]?.body,
    ).toBeUndefined();
  });

  it("permanently deletes a connector", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      new Response(null, { status: 204 }),
    );

    await expect(
      api.deleteConnector(id, "3"),
    ).resolves.toBeUndefined();

    expect(fetcher).toHaveBeenCalledWith(
      `${detailPath}?expected_revision=3`,

      expect.objectContaining({
        method: "DELETE",
        credentials: "same-origin",
      }),
    );
  });

  it("rejects credential-bearing responses", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({
        ...provisioned,
        token_secret: credentialRequest.token_secret,
      }),
    );

    await expect(
      api.replaceConnectorCredentials(
        id,
        credentialRequest,
      ),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("rejects replacement without a new revision", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse({
        ...provisioned,
        revision: "1",
      }),
    );

    await expect(
      api.replaceConnectorCredentials(
        id,
        credentialRequest,
      ),
    ).rejects.toMatchObject({
      kind: "invalid-response",
    });
  });

  it("preserves conflicts without retaining server diagnostics", async () => {
    const { api, fetcher } = createTestClient();

    fetcher.mockResolvedValue(
      jsonResponse(
        {
          error: credentialRequest.token_secret,
        },
        409,
      ),
    );

    await expect(
      api.replaceConnectorCredentials(
        id,
        credentialRequest,
      ),
    ).rejects.toMatchObject({
      kind: "http",
      status: 409,
      serverMessage: null,
    });
  });

  it("rejects malformed credentials before network access", async () => {
    const { api, fetcher } = createTestClient();

    await expect(
      api.replaceConnectorCredentials(
        id,
        {
          ...credentialRequest,
          token_secret: "invalid",
        },
      ),
    ).rejects.toMatchObject({
      kind: "invalid-request",
    });

    expect(fetcher).not.toHaveBeenCalled();
  });
});