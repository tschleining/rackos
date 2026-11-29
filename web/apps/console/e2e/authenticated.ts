import {
  readFileSync,
} from "node:fs";

import {
  test as base,
  type APIRequestContext,
} from "@playwright/test";

const ORIGIN =
  "https://127.0.0.1:18780";

const SESSION_COOKIE =
  "__Host-rackos_session";

interface FixtureCredentials {
  username: string;
  password: string;
}

type AuthenticatedState = Awaited<
  ReturnType<
    APIRequestContext["storageState"]
  >
>;

interface WorkerFixtures {
  authenticatedState: AuthenticatedState;
}

/**
 * Read credentials created by the isolated
 * browser-test administrator bootstrap.
 */
export function readFixtureCredentials():
  FixtureCredentials {
  const path =
    process.env.RACKOS_E2E_FIXTURE_FILE;

  if (!path) {
    throw new Error(
      "Browser fixture credentials are unavailable",
    );
  }

  const credentials: unknown = JSON.parse(
    readFileSync(path, "utf8"),
  );

  if (
    typeof credentials !== "object" ||
    credentials === null ||
    !("username" in credentials) ||
    !("password" in credentials) ||
    credentials.username !== "admin" ||
    typeof credentials.password !== "string" ||
    !/^[a-f0-9]{48}$/.test(credentials.password)
  ) {
    throw new Error(
      "Invalid browser fixture credentials",
    );
  }

  return {
    username: credentials.username,
    password: credentials.password,
  };
}

/**
 * Existing management UI regression tests share
 * one authenticated session per Playwright worker.
 *
 * Each test still receives an isolated browser
 * context. Session state is transferred in memory.
 */
export const test = base.extend<
  {},
  WorkerFixtures
>({
  authenticatedState: [
    async (
      { playwright },
      use,
    ) => {
      const client =
        await playwright.request.newContext({
          baseURL: ORIGIN,

          ignoreHTTPSErrors: false,

          timeout: 10_000,
        });

      let authenticated = false;

      try {
        const credentials =
          readFixtureCredentials();

        const response =
          await client.post(
            "/api/v1/auth/login",
            {
              headers: {
                Origin: ORIGIN,

                "X-RackOS-CSRF": "1",

                "Sec-Fetch-Site":
                  "same-origin",
              },

              data: credentials,

              maxRedirects: 0,
            },
          );

        if (response.status() !== 200) {
          throw new Error(
            `Browser fixture login failed (HTTP ${response.status()})`,
          );
        }

        authenticated = true;

        const state =
          await client.storageState();

        const cookie =
          state.cookies.find(
            (entry) =>
              entry.name === SESSION_COOKIE,
          );

        if (
          !cookie ||
          !cookie.secure ||
          !cookie.httpOnly ||
          cookie.sameSite !== "Strict" ||
          cookie.path !== "/"
        ) {
          throw new Error(
            "Invalid browser fixture session cookie",
          );
        }

        // Do not write session storage state
        // to disk or include it in test output.
        await use(state);
      } finally {
        try {
          if (authenticated) {
            const response =
              await client.post(
                "/api/v1/auth/logout",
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

            if (
              response.status() !== 204 &&
              response.status() !== 401
            ) {
              throw new Error(
                `Browser fixture logout failed (HTTP ${response.status()})`,
              );
            }
          }
        } finally {
          await client.dispose();
        }
      }
    },

    {
      scope: "worker",

      timeout: 30_000,
    },
  ],

  storageState: async (
    { authenticatedState },
    use,
  ) => {
    await use(authenticatedState);
  },
});

export {
  expect,
} from "@playwright/test";