import type {
  DiscoveryJobList,
  DiscoveryJobDetail,
} from "@rackos/api-client";

import {
  expect,
  test,
} from "./authenticated";

const ORIGIN = "https://127.0.0.1:18780";
const PATH = "/api/v1/discovery/jobs";

test(
  "discovery endpoints reject anonymous access",
  async ({ playwright }) => {
    const anonymous =
      await playwright.request.newContext({
        baseURL: ORIGIN,
        ignoreHTTPSErrors: false,
        storageState: {
          cookies: [],
          origins: [],
        },
      });

    try {
      const response = await anonymous.get(
        PATH,
      );

      expect(response.status()).toBe(401);

      const creation = await anonymous.post(
        PATH,
        {
          headers: {
            Origin: ORIGIN,
            "X-RackOS-CSRF": "1",
            "Sec-Fetch-Site": "same-origin",
          },

          data: {
            network: "192.168.254.10/32",
          },
        },
      );

      expect(creation.status()).toBe(401);
    } finally {
      await anonymous.dispose();
    }
  },
);

test(
  "discovery renders retained observations and recovered jobs",
  async ({ page }) => {
    const response = await page.request.get(
      PATH,
    );

    expect(response.status()).toBe(200);

    const list: DiscoveryJobList =
      await response.json();

    expect(list.total).toBe(2);

    const completed = list.jobs.find(
      (job) => job.state === "completed",
    );

    const interrupted = list.jobs.find(
      (job) => job.state === "interrupted",
    );

    expect(completed).toBeDefined();
    expect(interrupted).toBeDefined();

    expect(
      interrupted?.completed_at,
    ).not.toBeNull();

    const detailResponse =
      await page.request.get(
        `${PATH}/${completed!.id}`,
      );

    expect(
      detailResponse.status(),
    ).toBe(200);

    const detail: DiscoveryJobDetail =
      await detailResponse.json();

    expect(
      detail.result?.hosts.length,
    ).toBe(2);

    await page.goto("/");

    await page.getByRole("link", {
      name: "Discovery",
      exact: true,
    }).click();

    await expect(page).toHaveURL(
      `${ORIGIN}/discovery`,
    );

    await expect(
      page.getByRole("heading", {
        name: "Discovery",
        exact: true,
      }),
    ).toBeVisible();

    const history = page.getByRole(
      "region",
      { name: "Discovery history" },
    );

    await expect(
      history.getByText(
        "Interrupted",
        { exact: true },
      ),
    ).toBeVisible();

    await history.getByRole("button", {
      name: /192\.168\.254\.10\/31/,
    }).click();

    const results = page.getByRole(
      "region",
      { name: "Discovery results" },
    );

    await expect(results).toBeVisible();

    await expect(
      results.getByText(
        "192.168.254.10",
        { exact: true },
      ),
    ).toBeVisible();

    await expect(
      results.getByText(
        "Open",
        { exact: true },
      ),
    ).toBeVisible();

    // Unobserved addresses are hidden by default.
    await expect(
      results.getByText(
        "192.168.254.11",
        { exact: true },
      ),
    ).toHaveCount(0);

    await results.getByLabel(
      "Show all addresses",
    ).check();

    await expect(
      results.getByText(
        "192.168.254.11",
        { exact: true },
      ),
    ).toBeVisible();

    await expect(
      results.getByText(
        "Policy denied",
        { exact: true },
      ),
    ).toBeVisible();

    await results.getByLabel(
      "Search IP addresses",
    ).fill("192.168.254.11");

    await expect(
      results.getByText(
        "192.168.254.10",
        { exact: true },
      ),
    ).toHaveCount(0);

    await expect(
      results.getByText(
        "Showing 1 of 2 target addresses",
      ),
    ).toBeVisible();

    // Retained results survive browser reload.
    await page.reload();

    await history.getByRole("button", {
      name: /192\.168\.254\.10\/31/,
    }).click();

    await expect(results).toBeVisible();
  },
);

test(
  "discovery enforces default-deny authorization",
  async ({ page }) => {
    const initial = await page.request.get(
      PATH,
    );

    expect(initial.status()).toBe(200);

    const before = await initial.json();

    // A valid administrator session alone
    // is not sufficient for mutations.
    const missingCSRF =
      await page.request.post(PATH, {
        headers: {
          Origin: ORIGIN,
          "Sec-Fetch-Site": "same-origin",
        },

        data: {
          network: "192.168.254.10/32",
        },
      });

    expect(
      missingCSRF.status(),
    ).toBe(403);

    await page.goto("/discovery");

    await page.getByLabel(
      "Target network (CIDR)",
    ).fill("192.168.254.10/32");

    const start = page.getByRole("button", {
      name: "Start discovery",
      exact: true,
    });

    // Explicit operator confirmation is required.
    await expect(start).toBeDisabled();

    await page.getByRole("checkbox", {
      name: /I own or have permission/,
    }).check();

    await expect(start).toBeEnabled();

    const [rejection] = await Promise.all([
      page.waitForResponse(
        (response) =>
          new URL(response.url()).pathname === PATH &&
          response.request().method() === "POST",
      ),

      start.click(),
    ]);

    expect(rejection.status()).toBe(403);

    expect(
      await rejection.request().headerValue(
        "x-rackos-csrf",
      ),
    ).toBe("1");

    expect(
      await rejection.headerValue(
        "cache-control",
      ),
    ).toBe("no-store");

    await expect(
      page.getByText(
        /Discovery access was denied/,
      ),
    ).toBeVisible();

    await expect(
      page.getByRole("button", {
        name: "Acknowledge and continue",
      }),
    ).toBeVisible();

    await expect(start).toBeDisabled();

    const final = await page.request.get(
      PATH,
    );

    expect(final.status()).toBe(200);

    // Rejected discovery must not create a job.
    expect(
      await final.json(),
    ).toEqual(before);
  },
);