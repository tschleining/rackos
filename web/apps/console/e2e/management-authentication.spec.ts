import {
  expect,
  test,
  type Page,
} from "@playwright/test";

import {
  readFixtureCredentials,
} from "./authenticated";

const ORIGIN =
  "https://127.0.0.1:18780";

const SESSION_COOKIE =
  "__Host-rackos_session";

function loginHeading(page: Page) {
  return page.getByRole("heading", {
    name: "Administrator sign in",
    exact: true,
  });
}

function devicesHeading(page: Page) {
  return page.getByRole("heading", {
    name: "Devices",
    exact: true,
  });
}

function navigation(page: Page) {
  return page.getByRole("navigation", {
    name: "Main navigation",
  });
}

test(
  "real administrator authentication and cookie lifecycle",
  async ({
    context,
    page,
    playwright,
  }) => {
    test.setTimeout(60_000);

    const credentials =
      readFixtureCredentials();

    // Phase 1: anonymous management access.

    const anonymousResponse =
      await page.request.get(
        "/api/v1/devices",
        {
          maxRedirects: 0,
        },
      );

    expect(
      anonymousResponse.status(),
    ).toBe(401);

    const anonymousSession =
      await page.request.get(
        "/api/v1/auth/session",
      );

    expect(
      anonymousSession.status(),
    ).toBe(401);

    const response = await page.goto(
      "/devices",
    );

    expect(response?.status()).toBe(200);

    const securityDetails =
      await response?.securityDetails();

    expect(
      securityDetails?.protocol,
    ).toBe("TLS 1.3");

    expect(
      securityDetails?.issuer,
    ).toContain("RackOS Management CA");

    await expect(
      loginHeading(page),
    ).toBeVisible();

    await expect(
      navigation(page),
    ).toHaveCount(0);

    await expect(
      devicesHeading(page),
    ).toHaveCount(0);

    expect(
      (await context.cookies(ORIGIN))
        .some(
          (cookie) =>
            cookie.name === SESSION_COOKIE,
        ),
    ).toBe(false);

    // Phase 2: establish a second anonymous
    // tab before authenticating.

    const secondPage =
      await context.newPage();

    try {
      await secondPage.goto("/devices");

      await expect(
        loginHeading(secondPage),
      ).toBeVisible();

      await page.bringToFront();

      // Phase 3: sign in using the real
      // browser login form.

      await page.getByLabel(
        "Username",
      ).fill(credentials.username);

      await page.getByLabel(
        "Password",
      ).fill(credentials.password);

      const [loginResponse] =
        await Promise.all([
          page.waitForResponse(
            (response) =>
              new URL(response.url())
                .pathname ===
                "/api/v1/auth/login" &&
              response.request().method() ===
                "POST",
          ),

          page.getByRole("button", {
            name: "Sign in",
            exact: true,
          }).click(),
        ]);

      expect(
        loginResponse.status(),
      ).toBe(200);

      expect(
        await loginResponse.headerValue(
          "cache-control",
        ),
      ).toBe("no-store");

      await expect(
        devicesHeading(page),
      ).toBeVisible();

      await expect(page).toHaveURL(
        `${ORIGIN}/devices`,
      );

      await expect(
        navigation(page),
      ).toBeVisible();

      await expect(
        page.getByLabel("Password"),
      ).toHaveCount(0);

      // Phase 4: verify the browser accepted
      // a correctly configured session cookie.

      const cookies =
        await context.cookies(ORIGIN);

      const sessionCookies =
        cookies.filter(
          (cookie) =>
            cookie.name === SESSION_COOKIE,
        );

      expect(
        sessionCookies.length,
      ).toBe(1);

      const cookie = sessionCookies[0];

      if (!cookie) {
        throw new Error(
          "Administrator session cookie missing",
        );
      }

      expect(cookie.secure).toBe(true);

      expect(cookie.httpOnly).toBe(true);

      expect(cookie.sameSite).toBe("Strict");

      expect(cookie.path).toBe("/");

      expect(cookie.domain).toBe(
        "127.0.0.1",
      );

      // A browser-session cookie must not
      // have a persistent expiration date.
      expect(cookie.expires).toBe(-1);

      expect(
        cookie.value.length > 0,
      ).toBe(true);

      const cookieHeader =
        await loginResponse.headerValue(
          "set-cookie",
        );

      expect(
        cookieHeader !== null,
      ).toBe(true);

      // The __Host- cookie must not have
      // an explicit Domain attribute.
      expect(
        /;\s*domain=/i.test(
          cookieHeader ?? "",
        ),
      ).toBe(false);

      // Neither the password nor the session
      // token may appear in the login response.

      const loginPayload =
        await loginResponse.text();

      expect(
        loginPayload.includes(
          cookie.value,
        ),
      ).toBe(false);

      expect(
        loginPayload.includes(
          credentials.password,
        ),
      ).toBe(false);

      // HttpOnly cookies must not be readable
      // through ordinary browser JavaScript.

      const sessionVisibleToJavaScript =
        await page.evaluate(() =>
          document.cookie
            .split(";")
            .some(
              (entry) =>
                entry.trim().startsWith(
                  "__Host-rackos_session=",
                ),
            ),
        );

      expect(
        sessionVisibleToJavaScript,
      ).toBe(false);

      // Phase 5: protected management access
      // using the real browser cookie.

      const devices =
        await page.request.get(
          "/api/v1/devices",
        );

      expect(devices.status()).toBe(200);

      expect(
        await devices.json(),
      ).toEqual({
        devices: [],
        total: 0,
      });

      await expect(
        page.getByText(
          "No registered devices",
          {
            exact: true,
          },
        ),
      ).toBeVisible();

      // The second tab must independently
      // recognize the authenticated session.

      await expect(
        devicesHeading(secondPage),
      ).toBeVisible();

      await expect(
        navigation(secondPage),
      ).toBeVisible();

      // Phase 6: reload the protected page
      // without submitting credentials again.

      await page.reload();

      await expect(
        devicesHeading(page),
      ).toBeVisible();

      await expect(
        loginHeading(page),
      ).toHaveCount(0);

      const restoredSession =
        await page.request.get(
          "/api/v1/auth/session",
        );

      expect(
        restoredSession.status(),
      ).toBe(200);

      const restoredCookies =
        await context.cookies(ORIGIN);

      expect(
        restoredCookies.some(
          (entry) =>
            entry.name === SESSION_COOKIE &&
            entry.value === cookie.value,
        ),
      ).toBe(true);

      // Retain the original browser state
      // exclusively in memory so we can test
      // server-side revocation after logout.

      const previousStorageState =
        await context.storageState();

      // Phase 7: revoke the administrator
      // session using the real logout control.

      await page.bringToFront();

      const [logoutResponse] =
        await Promise.all([
          page.waitForResponse(
            (response) =>
              new URL(response.url())
                .pathname ===
                "/api/v1/auth/logout" &&
              response.request().method() ===
                "POST",
          ),

          page.getByRole("button", {
            name: "Sign out",
            exact: true,
          }).click(),
        ]);

      expect(
        logoutResponse.status(),
      ).toBe(204);

      await expect(
        loginHeading(page),
      ).toBeVisible();

      await expect(
        loginHeading(secondPage),
      ).toBeVisible();

      await expect(
        navigation(page),
      ).toHaveCount(0);

      await expect(
        navigation(secondPage),
      ).toHaveCount(0);

      expect(
        (await context.cookies(ORIGIN))
          .some(
            (entry) =>
              entry.name === SESSION_COOKIE,
          ),
      ).toBe(false);

      const loggedOutResponse =
        await page.request.get(
          "/api/v1/devices",
        );

      expect(
        loggedOutResponse.status(),
      ).toBe(401);

      await page.reload();

      await expect(
        loginHeading(page),
      ).toBeVisible();

      // Phase 8: replay the previously valid
      // session using a separate HTTP client.
      //
      // Cookie deletion alone must not be
      // responsible for authentication failure.

      const replayClient =
        await playwright.request.newContext({
          baseURL: ORIGIN,

          ignoreHTTPSErrors: false,

          storageState:
            previousStorageState,

          timeout: 10_000,
        });

      try {
        for (const path of [
          "/api/v1/auth/session",
          "/api/v1/devices",
          "/api/v1/devices/summary",
        ]) {
          const replayResponse =
            await replayClient.get(path, {
              maxRedirects: 0,
            });

          expect(
            replayResponse.status(),
          ).toBe(401);
        }

        // Revoked sessions must not be
        // recoverable through activity renewal.

        const activityResponse =
          await replayClient.post(
            "/api/v1/auth/activity",
            {
              headers: {
                Origin: ORIGIN,

                "X-RackOS-CSRF": "1",

                "Sec-Fetch-Site":
                  "same-origin",
              },

              maxRedirects: 0,
            },
          );

        expect(
          activityResponse.status(),
        ).toBe(401);
      } finally {
        await replayClient.dispose();
      }

      // Public status remains accessible
      // after administrator logout.

      const health =
        await page.request.get(
          "/healthz",
        );

      expect(health.status()).toBe(200);
    } finally {
      await secondPage.close();
    }
  },
);