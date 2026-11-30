import {
  defineConfig,
  devices,
} from "@playwright/test";

if (
  !process.env.NODE_EXTRA_CA_CERTS ||
  !process.env.RACKOS_E2E_FIXTURE_FILE
) {
  throw new Error(
    "Integrated browser tests require ./scripts/test-console-https.sh",
  );
}

if (
  process.env.NODE_TLS_REJECT_UNAUTHORIZED === "0"
) {
  throw new Error(
    "TLS certificate verification must be enabled",
  );
}

const suite = process.env.RACKOS_E2E_SUITE;

if (
  suite !== "management" &&
  suite !== "enrollment"
) {
  throw new Error(
    "RACKOS_E2E_SUITE must be management or enrollment",
  );
}

const enrollmentSuite =
  suite === "enrollment";

export default defineConfig({
  testDir: "./e2e",

  testMatch: enrollmentSuite
    ? "**/enrollment.spec.ts"
    : "**/*.spec.ts",

  testIgnore: enrollmentSuite
    ? []
    : ["**/enrollment.spec.ts"],

  outputDir: enrollmentSuite
    ? "./test-results/enrollment"
    : "./test-results/integrated",

  fullyParallel: false,
  workers: 1,

  forbidOnly: Boolean(process.env.CI),
  retries: 0,

  timeout: enrollmentSuite
    ? 90_000
    : 30_000,

  expect: {
    timeout: 10_000,
  },

  reporter: "list",

  use: {
    baseURL: "https://127.0.0.1:18780",

    ignoreHTTPSErrors: false,
    serviceWorkers: "block",

    trace: "off",
    screenshot: "off",
    video: "off",
  },

  projects: [
    {
      name: "chromium",

      use: {
        ...devices["Desktop Chrome"],
      },
    },
  ],
});