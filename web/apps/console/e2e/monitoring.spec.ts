
import type {
  Locator,
  Page,
} from "@playwright/test";

import type {
  MonitoringCheckConfig,
  MonitoringCheckStatus,
  MonitoringHistoryResponse,
} from "@rackos/api-client";

import {
  expect,
  test,
} from "./authenticated";

const ORIGIN =
  "https://127.0.0.1:18780";

const CHECKS_PATH =
  "/api/v1/monitoring/checks";

const CHECK_NAME =
  "Browser integration TCP check";

const config: MonitoringCheckConfig = {
  name: CHECK_NAME,

  type: "tcp",

  address: "192.168.254.254",

  port: 443,

  path: "",
  server_name: "",

  interval_seconds: 60,
  timeout_seconds: 5,
};

const mutationHeaders = {
  Origin: ORIGIN,

  "X-RackOS-CSRF": "1",

  "Sec-Fetch-Site": "same-origin",
};

function button(
  page: Page,
  name: string,
) {
  return page.getByRole("button", {
    name,
    exact: true,
  });
}

async function submitOperation(
  page: Page,

  control: Locator,

  method: string,

  path: string,

  expectedStatus: number,
) {
  const [response] =
    await Promise.all([
      page.waitForResponse(
        (candidate) =>
          new URL(candidate.url())
            .pathname === path &&
          candidate.request().method() ===
            method,
      ),

      control.click(),
    ]);

  expect(
    response.status(),
  ).toBe(expectedStatus);

  expect(
    await response.headerValue(
      "cache-control",
    ),
  ).toBe("no-store");

  expect(
    await response.request().headerValue(
      "x-rackos-csrf",
    ),
  ).toBe("1");

  expect(
    await response.request().headerValue(
      "origin",
    ),
  ).toBe(ORIGIN);

  return response;
}

async function readCheck(
  page: Page,
  checkID: string,
): Promise<MonitoringCheckStatus> {
  const response =
    await page.request.get(
      `${CHECKS_PATH}/${checkID}`,
    );

  expect(
    response.status(),
  ).toBe(200);

  return await response.json();
}

async function readHistory(
  page: Page,
  checkID: string,
): Promise<MonitoringHistoryResponse> {
  const response =
    await page.request.get(
      `${CHECKS_PATH}/${checkID}/history`,
    );

  expect(
    response.status(),
  ).toBe(200);

  return await response.json();
}

test(
  "monitoring endpoints reject anonymous access",
  async ({ playwright }) => {
    const anonymous =
    await playwright.request.newContext({
        baseURL: ORIGIN,

        ignoreHTTPSErrors: false,

        storageState: {
        cookies: [],
        origins: [],
        },

        timeout: 10_000,
    });

    const missingID =
      "00000000-0000-4000-8000-000000000001";

    try {
        const state =
            await anonymous.storageState();

        // Verify isolation without exposing
        // session cookie values in test output.
        expect(state.cookies.length).toBe(0);

        expect(state.origins.length).toBe(0);

        const session =
            await anonymous.get(
            "/api/v1/auth/session",
            );

        expect(session.status()).toBe(401);

        for (const path of [
        CHECKS_PATH,

        `${CHECKS_PATH}/${missingID}`,

        `${CHECKS_PATH}/${missingID}/history`,
      ]) {
        const response =
          await anonymous.get(path, {
            maxRedirects: 0,
          });

        expect(
          response.status(),
        ).toBe(401);
      }

      const creation =
        await anonymous.post(
          CHECKS_PATH,

          {
            headers: mutationHeaders,

            data: config,

            maxRedirects: 0,
          },
        );

      expect(
        creation.status(),
      ).toBe(401);
    } finally {
      await anonymous.dispose();
    }
  },
);

test(
  "real native monitoring administrative lifecycle",
  async ({ page }) => {
    test.setTimeout(90_000);

    // Phase 1: verify the isolated appliance
    // begins without monitoring configurations.

    const initial =
      await page.request.get(
        CHECKS_PATH,
      );

    expect(initial.status()).toBe(200);

    expect(
      await initial.json(),
    ).toEqual({
      checks: [],
      total: 0,
    });

    await page.goto("/monitoring");

    await expect(
      page.getByRole("heading", {
        name: "Monitoring",
        exact: true,
      }),
    ).toBeVisible();

    await expect(
      page.getByText(
        "No configured health checks",
        { exact: true },
      ),
    ).toBeVisible();

    // Phase 2: reject a mutation without
    // the required CSRF header.

    const rejected =
      await page.request.post(
        CHECKS_PATH,

        {
          headers: {
            Origin: ORIGIN,

            "Sec-Fetch-Site":
              "same-origin",
          },

          data: config,

          maxRedirects: 0,
        },
      );

    expect(
      rejected.status(),
    ).toBe(403);

    // Phase 3: create a disabled check
    // through the actual browser form.

    await page.getByRole("link", {
      name: "Create check",
      exact: true,
    }).click();

    await expect(page).toHaveURL(
      `${ORIGIN}/monitoring/new`,
    );

    await page.getByLabel(
      "Check name",
    ).fill(config.name);

    await page.getByLabel(
      "Target address",
    ).fill(config.address);

    await page.getByLabel(
      "Target port",
    ).fill(String(config.port));

    const creation =
      await submitOperation(
        page,

        button(page, "Create check"),

        "POST",

        CHECKS_PATH,

        201,
      );

    expect(
      creation.request().postDataJSON(),
    ).toEqual(config);

    const created:
      MonitoringCheckStatus =
        await creation.json();

    const checkID = created.id;

    const detailPath =
      `${CHECKS_PATH}/${checkID}`;

    expect(checkID).toMatch(
      /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/,
    );

    expect(
      await creation.headerValue(
        "location",
      ),
    ).toBe(detailPath);

    expect(created.revision).toBe("1");
    expect(created.enabled).toBe(false);
    expect(created.state).toBe("disabled");

    expect(
      created.latest_result,
    ).toBeNull();

    await expect(page).toHaveURL(
      `${ORIGIN}/monitoring/${checkID}`,
    );

    await expect(
      page.getByText(
        "Creation committed.",
        { exact: true },
      ),
    ).toBeVisible();

    expect(
      await readCheck(page, checkID),
    ).toEqual(created);

    expect(
      await readHistory(page, checkID),
    ).toEqual({
      results: [],
      next_cursor: null,
    });

    // Phase 4: replace configuration while
    // preserving its disabled state.

    await page.getByRole("link", {
      name: "Edit configuration",
      exact: true,
    }).click();

    await expect(
      page.getByLabel(
        "Execution interval (seconds)",
      ),
    ).toHaveValue("60");

    await page.getByLabel(
      "Execution interval (seconds)",
    ).fill("30");

    const updatedConfig:
      MonitoringCheckConfig = {
        ...config,

        interval_seconds: 30,
      };

    const update =
      await submitOperation(
        page,

        button(
          page,
          "Save configuration",
        ),

        "PUT",

        detailPath,

        200,
      );

    expect(
      update.request().postDataJSON(),
    ).toEqual({
      ...updatedConfig,

      expected_revision: "1",
    });

    const updated:
      MonitoringCheckStatus =
        await update.json();

    expect(updated.revision).toBe("2");

    expect(
      updated.interval_seconds,
    ).toBe(30);

    expect(updated.enabled).toBe(false);
    expect(updated.state).toBe("disabled");

    await expect(page).toHaveURL(
      `${ORIGIN}/monitoring/${checkID}`,
    );

    // Phase 5: verify that a stale revision
    // cannot overwrite the current config.

    const conflict =
      await page.request.put(
        detailPath,

        {
          headers: mutationHeaders,

          data: {
            ...config,

            expected_revision: "1",
          },

          maxRedirects: 0,
        },
      );

    expect(
      conflict.status(),
    ).toBe(409);

    const afterConflict =
      await readCheck(page, checkID);

    expect(
      afterConflict.revision,
    ).toBe("2");

    expect(
      afterConflict.interval_seconds,
    ).toBe(30);

    // Phase 6: explicitly enable execution.

    await button(
      page,
      "Enable check",
    ).click();

    const enablement =
      await submitOperation(
        page,

        button(
          page,
          "Confirm enablement",
        ),

        "POST",

        `${detailPath}/enable`,

        200,
      );

    expect(
      enablement.request().postDataJSON(),
    ).toEqual({
      expected_revision: "2",
    });

    const enabled:
      MonitoringCheckStatus =
        await enablement.json();

    expect(enabled.revision).toBe("3");
    expect(enabled.enabled).toBe(true);
    expect(enabled.state).toBe("unknown");

    // Phase 7: wait for the actual scheduler
    // to publish a destination-policy result.
    //
    // The appliance is configured to deny
    // all outbound monitoring destinations.

    const latestExecution =
      page.getByRole("region", {
        name: "Latest execution",
      });

    await expect(
      latestExecution.getByText(
        "Destination policy denied",

        {
          exact: true,
        },
      ),
    ).toBeVisible({
      timeout: 45_000,
    });

    const executed =
      await readCheck(page, checkID);

    expect(executed.enabled).toBe(true);
    expect(executed.revision).toBe("3");
    expect(executed.state).toBe("unknown");

    expect(
      executed.latest_result,
    ).toMatchObject({
      check_id: checkID,

      revision: "3",

      classification: "policy_denied",

      http_status: null,
    });

    const historySection =
      page.getByRole("region", {
        name: "Execution history",
      });

    await button(
      page,
      "Refresh history",
    ).click();

    const historyTable =
      historySection.getByRole(
        "table",
        {
          name:
            "Monitoring execution history",
        },
      );

    await expect(
      historyTable.getByText(
        "Destination policy denied",

        {
          exact: true,
        },
      ).first(),
    ).toBeVisible();

    const executedHistory =
      await readHistory(
        page,
        checkID,
      );

    expect(
      executedHistory.results.length,
    ).toBeGreaterThan(0);

    expect(
      executedHistory.results.some(
        (result) =>
          result.check_id === checkID &&
          result.revision === "3" &&
          result.classification ===
            "policy_denied",
      ),
    ).toBe(true);

    // Phase 8: disable execution and
    // verify retained history survives.

    await button(
      page,
      "Disable check",
    ).click();

    const disablement =
      await submitOperation(
        page,

        button(
          page,
          "Confirm disablement",
        ),

        "POST",

        `${detailPath}/disable`,

        200,
      );

    expect(
      disablement.request().postDataJSON(),
    ).toEqual({
      expected_revision: "3",
    });

    const disabled:
      MonitoringCheckStatus =
        await disablement.json();

    expect(disabled.revision).toBe("4");
    expect(disabled.enabled).toBe(false);
    expect(disabled.state).toBe("disabled");

    expect(
      disabled.latest_result,
    ).toBeNull();

    await expect(
      button(page, "Enable check"),
    ).toBeEnabled();

    await expect(
      historyTable.getByText(
        "Other revision",

        {
          exact: true,
        },
      ).first(),
    ).toBeVisible();

    const retained =
      await readHistory(
        page,
        checkID,
      );

    expect(
      retained.results.some(
        (result) =>
          result.revision === "3" &&
          result.classification ===
            "policy_denied",
      ),
    ).toBe(true);

    // Phase 9: explicitly delete the check
    // and its associated execution history.

    await button(
      page,
      "Delete check",
    ).click();

    await expect(
      page.getByText(
        /This operation cannot be undone/,
      ),
    ).toBeVisible();

    const deletion =
      await submitOperation(
        page,

        button(
          page,
          "Confirm deletion",
        ),

        "DELETE",

        detailPath,

        204,
      );

    expect(
      new URL(deletion.url()).search,
    ).toBe("?expected_revision=4");

    expect(
      deletion.request().postData() ?? "",
    ).toBe("");

    expect(
      await deletion.text(),
    ).toBe("");

    await expect(page).toHaveURL(
      `${ORIGIN}/monitoring`,
    );

    await expect(
      page.getByText(
        "Deletion committed.",

        {
          exact: true,
        },
      ),
    ).toBeVisible();

    await expect(
      page.getByText(
        "No configured health checks",

        {
          exact: true,
        },
      ),
    ).toBeVisible();

    const remaining =
      await page.request.get(
        CHECKS_PATH,
      );

    expect(remaining.status()).toBe(200);

    expect(
      await remaining.json(),
    ).toEqual({
      checks: [],
      total: 0,
    });

    for (const path of [
      detailPath,

      `${detailPath}/history`,
    ]) {
      const response =
        await page.request.get(path);

      expect(
        response.status(),
      ).toBe(404);
    }

    // Phase 10: a direct link to the
    // deleted check must not expose
    // obsolete configuration or controls.

    await page.goto(
      `/monitoring/${checkID}`,
    );

    await expect(
      page.getByRole("heading", {
        name: "Monitoring check not found",
      }),
    ).toBeVisible();

    await expect(
      button(page, "Delete check"),
    ).toHaveCount(0);

    await expect(
      button(page, "Enable check"),
    ).toHaveCount(0);

    await expect(
      page.getByRole("table", {
        name:
          "Monitoring execution history",
      }),
    ).toHaveCount(0);
  },
);
