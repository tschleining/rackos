import type {
  Page,
} from "@playwright/test";

import type {
  ConnectorConfiguration,
  ConnectorObservation,
  ConnectorHistoryResponse,
} from "@rackos/api-client";

import {
  expect,
  test,
} from "./authenticated";

const PATH = "/api/v1/connectors";
const NAME = "Browser integration Proxmox";

async function readConnector(
  page: Page,
  id: string,
): Promise<ConnectorObservation> {
  const response = await page.request.get(
    `${PATH}/${id}`,
  );

  expect(response.status()).toBe(200);

  return response.json();
}

async function clickMutation(
  page: Page,
  label: string,
  method: string,
  path: string,
  status: number,
) {
  const [response] = await Promise.all([
    page.waitForResponse(
      (candidate) =>
        new URL(candidate.url()).pathname === path &&
        candidate.request().method() === method,
    ),

    page.getByRole("button", {
      name: label,
      exact: true,
    }).click(),
  ]);

  expect(response.status()).toBe(status);

  expect(
    await response.headerValue("cache-control"),
  ).toBe("no-store");

  expect(
    await response.request().headerValue(
      "x-rackos-csrf",
    ),
  ).toBe("1");

  return response;
}

test(
  "connector endpoints reject anonymous access",
  async ({ playwright }) => {
    const anonymous =
      await playwright.request.newContext({
        baseURL: "https://127.0.0.1:18780",
        ignoreHTTPSErrors: false,

        storageState: {
          cookies: [],
          origins: [],
        },
      });

    const id =
      "00000000-0000-4000-8000-000000000001";

    try {
      for (const path of [
        PATH,
        `${PATH}/${id}`,
        `${PATH}/${id}/history`,
      ]) {
        const response =
          await anonymous.get(path);

        expect(response.status()).toBe(401);
      }

      const response =
        await anonymous.post(PATH, {
          headers: {
            Origin: "https://127.0.0.1:18780",
            "X-RackOS-CSRF": "1",
            "Sec-Fetch-Site": "same-origin",
          },

          data: {},
        });

      expect(response.status()).toBe(401);
    } finally {
      await anonymous.dispose();
    }
  },
);

test(
  "native connector administrative lifecycle",
  async ({ page }) => {
    test.setTimeout(90_000);

    await page.goto("/connectors");

    await expect(
      page.getByRole("heading", {
        name: "Connectors",
        exact: true,
      }),
    ).toBeVisible();

    await expect(
      page.getByText("No connectors configured"),
    ).toBeVisible();

    // Create a disabled connector.

    await page.getByRole("button", {
      name: "Add connector",
      exact: true,
    }).click();

    await page.getByLabel(
      "Connector name",
    ).fill(NAME);

    await page.getByLabel(
      "Target IPv4 address",
    ).fill("192.168.254.254");

    const creation = await clickMutation(
      page,
      "Create connector",
      "POST",
      PATH,
      201,
    );

    const created: ConnectorConfiguration =
      await creation.json();

    const id = created.id;
    const detailPath = `${PATH}/${id}`;

    expect(created.revision).toBe("1");
    expect(created.enabled).toBe(false);
    expect(
      created.credentials_provisioned,
    ).toBe(false);

    await page.getByRole("button", {
      name: new RegExp(NAME),
    }).click();

    await expect(
      page.getByRole("button", {
        name: "Enable collection",
        exact: true,
      }),
    ).toBeDisabled();

    // Update the collection configuration.

    await page.getByRole("button", {
      name: "Edit configuration",
      exact: true,
    }).click();

    await page.getByLabel(
      "Collection interval (seconds)",
    ).fill("30");

    await clickMutation(
      page,
      "Save configuration",
      "PUT",
      detailPath,
      200,
    );

    const updated = await readConnector(
      page,
      id,
    );

    expect(updated.revision).toBe("2");
    expect(updated.interval_seconds).toBe(30);

    // Provision synthetic credentials.

    await page.getByRole("button", {
      name: "Configure credentials",
      exact: true,
    }).click();

    await page.getByLabel(
      "API token ID",
      { exact: true },
    ).fill("rackos@pve!monitoring");

    await page.getByLabel(
      "API token secret",
      { exact: true },
    ).fill(
      "9f36b1c2-7a84-4d59-b321-8e6c02f147ad",
    );

    const provision = await clickMutation(
      page,
      "Save credentials",
      "PUT",
      `${detailPath}/credentials`,
      200,
    );

    const provisioned: ConnectorConfiguration =
      await provision.json();

    expect(provisioned.revision).toBe("3");

    expect(
      provisioned.credentials_provisioned,
    ).toBe(true);

    expect(
      provisioned.credential_generation,
    ).toBe("1");

    expect(provisioned.enabled).toBe(false);

    expect(provisioned).not.toHaveProperty(
      "token_secret",
    );

    expect(provisioned).not.toHaveProperty(
      "token_id",
    );

    expect(provisioned).not.toHaveProperty(
      "ca_bundle",
    );

    // Enable the actual collection scheduler.

    await clickMutation(
      page,
      "Enable collection",
      "POST",
      `${detailPath}/enable`,
      200,
    );

    // The test appliance denies all outbound
    // connector destinations.

    await expect.poll(
      async () => {
        const observation =
          await readConnector(page, id);

        return observation.latest_collection
          ?.classification;
      },

      {
        timeout: 45_000,
      },
    ).toBe("policy_denied");

    const observed = await readConnector(
      page,
      id,
    );

    expect(observed.enabled).toBe(true);

    expect(observed.availability)
      .toBe("unavailable");

    expect(observed.snapshot).toBeNull();

    expect(observed.freshness).toBe("none");

    const historyResponse =
      await page.request.get(
        `${detailPath}/history`,
      );

    expect(historyResponse.status()).toBe(200);

    const history: ConnectorHistoryResponse =
      await historyResponse.json();

    expect(history.results.length)
      .toBeGreaterThan(0);

    expect(
      history.results[0]?.classification,
    ).toBe("policy_denied");

    await expect(
      page.getByText(
        /appliance network policy denied/,
      ),
    ).toBeVisible();

    await expect(
      page.getByText(
        "No resource snapshot",
        { exact: true },
      ),
    ).toBeVisible();

    // Disable collection.

    await clickMutation(
      page,
      "Disable collection",
      "POST",
      `${detailPath}/disable`,
      200,
    );

    const disabled = await readConnector(
      page,
      id,
    );

    expect(disabled.enabled).toBe(false);

    expect(disabled.availability)
      .toBe("disabled");

    // Remove stored credentials.

    page.once("dialog", (dialog) =>
      dialog.accept(),
    );

    await clickMutation(
      page,
      "Remove credentials",
      "DELETE",
      `${detailPath}/credentials`,
      200,
    );

    const removed = await readConnector(
      page,
      id,
    );

    expect(
      removed.credentials_provisioned,
    ).toBe(false);

    expect(removed.credential_generation)
      .toBe("1");

    // Delete the connector and retained history.

    page.once("dialog", (dialog) =>
      dialog.accept(),
    );

    await clickMutation(
      page,
      "Delete connector",
      "DELETE",
      detailPath,
      204,
    );

    await expect(
      page.getByText("No connectors configured"),
    ).toBeVisible();

    const missing =
      await page.request.get(detailPath);

    expect(missing.status()).toBe(404);

    const missingHistory =
      await page.request.get(
        `${detailPath}/history`,
      );

    expect(missingHistory.status()).toBe(404);
  },
);