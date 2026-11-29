import { spawn } from "node:child_process";

import {
  existsSync,
  readFileSync,
  statSync,
} from "node:fs";

import {
  dirname,
  join,
} from "node:path";

import {
  expect,
  test,
  type Page,
} from "@playwright/test";

import type {
  Enrollment,
} from "@rackos/api-client";

import {
  readFixtureCredentials,
} from "./authenticated";

const ORIGIN =
  "https://127.0.0.1:18780";

const AGENT_ADDRESS =
  "127.0.0.1:18751";

const LIST_PATH =
  "/api/v1/enrollments";

const mutationHeaders = {
  Origin: ORIGIN,
  "X-RackOS-CSRF": "1",
  "Sec-Fetch-Site": "same-origin",
};

type AgentExit = {
  code: number | null;
  signal: NodeJS.Signals | null;
  spawnFailed: boolean;
};

function fixtureRoot(): string {
  const credentialsPath =
    process.env.RACKOS_E2E_FIXTURE_FILE;

  if (
    process.env.RACKOS_E2E_SUITE !==
      "enrollment" ||
    !credentialsPath
  ) {
    throw new Error(
      "Isolated enrollment browser fixture is required",
    );
  }

  const root = dirname(credentialsPath);

  if (
    !statSync(root).isDirectory() ||
    (statSync(root).mode & 0o077) !== 0
  ) {
    throw new Error(
      "Enrollment fixture directory is not private",
    );
  }

  return root;
}

/**
 * Read only a public identity from an agent state file.
 *
 * Never return, log or attach the complete state
 * document because it contains agent credentials.
 */
function readPublicIdentity(
  path: string,
  field: "request_id" | "device_id",
): string {
  const data = readFileSync(path);

  try {
    const document: unknown = JSON.parse(
      data.toString("utf8"),
    );

    if (
      typeof document !== "object" ||
      document === null ||
      Array.isArray(document)
    ) {
      throw new Error("Invalid state");
    }

    const value = (
      document as Record<string, unknown>
    )[field];

    const pattern =
      field === "request_id"
        ? /^[0-9a-f]{32}$/
        : /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

    if (
      typeof value !== "string" ||
      value.length !==
        (field === "request_id" ? 32 : 36) ||
      !pattern.test(value)
    ) {
      throw new Error("Invalid identity");
    }

    return value;
  } catch {
    // Do not include raw JSON or parsing diagnostics.
    throw new Error(
      "Unable to read public agent identity",
    );
  } finally {
    data.fill(0);
  }
}

function startAgent(
  root: string,
  name: "approve" | "reject",
) {
  const stateDir = join(
    root,
    `agent-${name}`,
  );

  const invitationPath = join(
    root,
    `${name}.invitation`,
  );

  const caPath = join(
    root,
    "appliance",
    "pki",
    "ca.crt",
  );

  const invitation =
    readFileSync(invitationPath);

  // Credentials are supplied through standard
  // input, never arguments or environment variables.
  const child = spawn(
    join(root, "rackos-agent"),
    [
      "enroll",
      "--address", AGENT_ADDRESS,
      "--ca", caPath,
      "--state-dir", stateDir,
    ],
    {
      stdio: [
        "pipe",
        "ignore",
        "ignore",
      ],
    },
  );

  let result: AgentExit | null = null;
  let spawnFailed = false;

  const closed = new Promise<void>(
    (resolve) => {
      child.once("error", () => {
        spawnFailed = true;
      });

      child.once("close", (code, signal) => {
        result = {
          code,
          signal,
          spawnFailed,
        };

        resolve();
      });
    },
  );

  // An early process failure must not create
  // an unhandled broken-pipe exception.
  child.stdin.on("error", () => {
    invitation.fill(0);
  });

  child.stdin.end(invitation, () => {
    invitation.fill(0);
  });

  async function waitForClose(
    timeoutMs: number,
  ): Promise<boolean> {
    let timer:
      ReturnType<typeof setTimeout> | undefined;

    try {
      return await Promise.race([
        closed.then(() => true),

        new Promise<boolean>((resolve) => {
          timer = setTimeout(
            () => resolve(false),
            timeoutMs,
          );
        }),
      ]);
    } finally {
      if (timer !== undefined) {
        clearTimeout(timer);
      }
    }
  }

  return {
    stateDir,

    pendingPath: join(
      stateDir,
      "pending-enrollment.json",
    ),

    completedPath: join(
      stateDir,
      "agent.json",
    ),

    exitResult: () => result,

    async stop(): Promise<void> {
      if (result !== null) {
        return;
      }

      child.kill("SIGTERM");

      if (await waitForClose(3_000)) {
        return;
      }

      child.kill("SIGKILL");

      if (!(await waitForClose(3_000))) {
        throw new Error(
          "Enrollment test agent did not stop",
        );
      }
    },
  };
}

type TestAgent = ReturnType<typeof startAgent>;

async function readEnrollmentState(
  page: Page,
  requestID: string,
): Promise<string> {
  const response = await page.request.get(
    `${LIST_PATH}/${requestID}`,
  );

  if (response.status() !== 200) {
    return `HTTP ${response.status()}`;
  }

  const record: Enrollment =
    await response.json();

  return record.state;
}

async function waitForPending(
  page: Page,
  agent: TestAgent,
): Promise<string> {
  await expect.poll(
    () => existsSync(agent.pendingPath),
    {
      timeout: 15_000,
    },
  ).toBe(true);

  expect(
    statSync(agent.pendingPath).mode & 0o777,
  ).toBe(0o600);

  expect(
    existsSync(agent.completedPath),
  ).toBe(false);

  const requestID = readPublicIdentity(
    agent.pendingPath,
    "request_id",
  );

  // Local persistence intentionally precedes
  // submission to the appliance.
  await expect.poll(
    () => readEnrollmentState(
      page,
      requestID,
    ),
    {
      timeout: 15_000,
    },
  ).toBe("pending");

  expect(agent.exitResult()).toBeNull();

  return requestID;
}

async function signIn(
  page: Page,
): Promise<void> {
  const credentials =
    readFixtureCredentials();

  await page.getByLabel(
    "Username",
  ).fill(credentials.username);

  await page.getByLabel(
    "Password",
  ).fill(credentials.password);

  await page.getByRole("button", {
    name: "Sign in",
    exact: true,
  }).click();

  await expect(
    page.getByRole("heading", {
      name: "Enrollments",
      exact: true,
    }),
  ).toBeVisible();
}

async function openEnrollment(
  page: Page,
  requestID: string,
): Promise<void> {
  const row = page.getByRole("row").filter({
    hasText: requestID,
  });

  await expect(row).toHaveCount(1);

  await row.getByRole("link").click();

  await expect(
    page.getByRole("heading", {
      name: "Enrollment request",
      exact: true,
    }),
  ).toBeVisible();

  await expect(
    page.getByText(requestID, {
      exact: true,
    }),
  ).toBeVisible();

  await expect(
    page.getByText(
      "Unverified agent metadata",
      { exact: true },
    ),
  ).toBeVisible();

  await expect(
    page.getByRole("button", {
      name: "Approve",
      exact: true,
    }),
  ).toBeEnabled();
}

async function confirmDecision(
  page: Page,
  requestID: string,
  action: "approve" | "reject",
): Promise<void> {
  const label =
    action === "approve"
      ? "Approve"
      : "Reject";

  await page.getByRole("button", {
    name: label,
    exact: true,
  }).click();

  const dialog = page.getByRole("dialog", {
    name: `${label} enrollment?`,
  });

  await expect(dialog).toBeVisible();

  await expect(
    dialog.getByText(requestID, {
      exact: true,
    }),
  ).toBeVisible();

  const endpoint =
    `${LIST_PATH}/${requestID}/${action}`;

  const [response] = await Promise.all([
    page.waitForResponse(
      (candidate) =>
        new URL(candidate.url()).pathname ===
          endpoint &&
        candidate.request().method() ===
          "POST",
    ),

    dialog.getByRole("button", {
      name: `${label} enrollment`,
      exact: true,
    }).click(),
  ]);

  expect(response.status()).toBe(200);

  expect(
    await response.headerValue(
      "cache-control",
    ),
  ).toBe("no-store");

  const request = response.request();

  expect(
    await request.headerValue(
      "x-rackos-csrf",
    ),
  ).toBe("1");

  expect(
    await request.headerValue("origin"),
  ).toBe(ORIGIN);

  expect(
    request.postData() ?? "",
  ).toBe("");

  const result: Enrollment =
    await response.json();

  expect(result.id).toBe(requestID);

  expect(result.state).toBe(
    action === "approve"
      ? "approved"
      : "rejected",
  );

  expect(
    result.decision_at !== undefined,
  ).toBe(true);

  expect(
    result.completed_device_id,
  ).toBeUndefined();
}

test(
  "real agent enrollment through the administrator console",
  async ({ page }) => {
    const root = fixtureRoot();

    const agents: TestAgent[] = [];

    const pageErrors: string[] = [];

    page.on("pageerror", () => {
      // Do not retain arbitrary exception content.
      pageErrors.push("Browser execution failure");
    });

    try {
      // Phase 1: anonymous enrollment management
      // access must remain unavailable.
      const anonymous =
        await page.request.get(LIST_PATH);

      expect(
        anonymous.status(),
      ).toBe(401);

      await page.goto("/enrollments");

      await expect(
        page.getByRole("heading", {
          name: "Administrator sign in",
        }),
      ).toBeVisible();

      await expect(
        page.getByRole("navigation", {
          name: "Main navigation",
        }),
      ).toHaveCount(0);

      await signIn(page);

      await expect(
        page.getByText(
          "No pending enrollment requests",
        ),
      ).toBeVisible();

      // Phase 2: start two independent real agents.
      const approvingAgent = startAgent(
        root,
        "approve",
      );

      agents.push(approvingAgent);

      const rejectingAgent = startAgent(
        root,
        "reject",
      );

      agents.push(rejectingAgent);

      const approvedRequestID =
        await waitForPending(
          page,
          approvingAgent,
        );

      const rejectedRequestID =
        await waitForPending(
          page,
          rejectingAgent,
        );

      expect(
        approvedRequestID === rejectedRequestID,
      ).toBe(false);

      // Pending enrollment must not register
      // any devices or activate monitoring.
      const devicesBefore =
        await page.request.get(
          "/api/v1/devices",
        );

      expect(
        devicesBefore.status(),
      ).toBe(200);

      expect(
        await devicesBefore.json(),
      ).toEqual({
        devices: [],
        total: 0,
      });

      await page.getByRole("button", {
        name: "Refresh",
        exact: true,
      }).click();

      await openEnrollment(
        page,
        approvedRequestID,
      );

      // Phase 3: verify backend CSRF enforcement
      // independently of the browser controls.
      const approvalEndpoint =
        `${LIST_PATH}/${approvedRequestID}/approve`;

      const missingCSRF =
        await page.request.post(
          approvalEndpoint,
          {
            headers: {
              Origin: ORIGIN,

              "Sec-Fetch-Site":
                "same-origin",
            },
          },
        );

      expect(
        missingCSRF.status(),
      ).toBe(403);

      expect(
        await readEnrollmentState(
          page,
          approvedRequestID,
        ),
      ).toBe("pending");

      // Phase 4: native modal cancellation must
      // not submit an enrollment decision.
      let browserDecisions = 0;

      page.on("request", (request) => {
        const path = new URL(
          request.url(),
        ).pathname;

        if (
          request.method() === "POST" &&
          /^\/api\/v1\/enrollments\/[0-9a-f]{32}\/(?:approve|reject)$/.test(
            path,
          )
        ) {
          browserDecisions++;
        }
      });

      const approveButton =
        page.getByRole("button", {
          name: "Approve",
          exact: true,
        });

      await approveButton.click();

      const approvalDialog =
        page.getByRole("dialog", {
          name: "Approve enrollment?",
        });

      await expect(
        approvalDialog,
      ).toBeVisible();

      // Verify native dialog focus management.
      await expect.poll(
        () => approvalDialog.evaluate(
          (element) =>
            element.contains(
              document.activeElement,
            ),
        ),
      ).toBe(true);

      await page.keyboard.press("Escape");

      await expect(
        approvalDialog,
      ).toHaveCount(0);

      expect(browserDecisions).toBe(0);

      await approveButton.click();

      await approvalDialog.getByRole(
        "button",
        {
          name: "Cancel",
          exact: true,
        },
      ).click();

      await expect(
        approvalDialog,
      ).toHaveCount(0);

      expect(browserDecisions).toBe(0);

      expect(
        await readEnrollmentState(
          page,
          approvedRequestID,
        ),
      ).toBe("pending");

      // Phase 5: approve the first agent
      // through the actual HTTPS console.
      await confirmDecision(
        page,
        approvedRequestID,
        "approve",
      );

      expect(browserDecisions).toBe(1);

      await expect(
        page.getByText(
          "Enrollment approval committed.",
        ),
      ).toBeVisible();

      // The actual agent must observe approval,
      // complete through gRPC, and publish its
      // registered local identity.
      await expect.poll(
        () => approvingAgent.exitResult(),
        {
          timeout: 20_000,
        },
      ).toEqual({
        code: 0,
        signal: null,
        spawnFailed: false,
      });

      expect(
        existsSync(
          approvingAgent.completedPath,
        ),
      ).toBe(true);

      expect(
        existsSync(
          approvingAgent.pendingPath,
        ),
      ).toBe(false);

      expect(
        statSync(
          approvingAgent.completedPath,
        ).mode & 0o777,
      ).toBe(0o600);

      const deviceID =
        readPublicIdentity(
          approvingAgent.completedPath,
          "device_id",
        );

      await expect.poll(
        () => readEnrollmentState(
          page,
          approvedRequestID,
        ),
      ).toBe("completed");

      await expect(
        page.getByRole("link", {
          name: deviceID,
          exact: true,
        }),
      ).toBeVisible();

      await expect(
        page.getByRole("button", {
          name: "Approve",
          exact: true,
        }),
      ).toHaveCount(0);

      // A repeated approval must be rejected
      // even if the UI controls are bypassed.
      const repeatedApproval =
        await page.request.post(
          approvalEndpoint,
          {
            headers: mutationHeaders,
          },
        );

      expect(
        repeatedApproval.status(),
      ).toBe(409);

      // Phase 6: reject the second agent.
      await page.getByRole("link", {
        name: "Back to enrollments",
      }).click();

      await openEnrollment(
        page,
        rejectedRequestID,
      );

      await confirmDecision(
        page,
        rejectedRequestID,
        "reject",
      );

      expect(browserDecisions).toBe(2);

      await expect(
        page.getByText(
          "Enrollment rejection committed.",
        ),
      ).toBeVisible();

      await expect.poll(
        () => rejectingAgent.exitResult(),
        {
          timeout: 20_000,
        },
      ).toEqual({
        code: 1,
        signal: null,
        spawnFailed: false,
      });

      expect(
        existsSync(
          rejectingAgent.completedPath,
        ),
      ).toBe(false);

      expect(
        existsSync(
          rejectingAgent.pendingPath,
        ),
      ).toBe(true);

      expect(
        await readEnrollmentState(
          page,
          rejectedRequestID,
        ),
      ).toBe("rejected");

      await expect(
        page.getByRole("button", {
          name: "Reject",
          exact: true,
        }),
      ).toHaveCount(0);

      // Phase 7: exactly one device must have
      // registered across both enrollment attempts.
      const devicesAfter =
        await page.request.get(
          "/api/v1/devices",
        );

      expect(
        devicesAfter.status(),
      ).toBe(200);

      const deviceList:
        {
          total: number;
          devices: { id: string }[];
        } = await devicesAfter.json();

      expect(deviceList.total).toBe(1);

      expect(
        deviceList.devices.map(
          (device) => device.id,
        ),
      ).toEqual([deviceID]);

      await page.getByRole("link", {
        name: "Back to enrollments",
      }).click();

      await expect(
        page.getByText(
          "No pending enrollment requests",
        ),
      ).toBeVisible();

      // Both enrollment histories remain available.
      await page.getByLabel(
        "Enrollment state",
      ).selectOption("all");

      await expect(
        page.getByRole("row").filter({
          hasText: approvedRequestID,
        }),
      ).toContainText("Completed");

      await expect(
        page.getByRole("row").filter({
          hasText: rejectedRequestID,
        }),
      ).toContainText("Rejected");

      // Phase 8: logout must lock enrollment
      // information and mutation endpoints.
      await page.getByRole("button", {
        name: "Sign out",
        exact: true,
      }).click();

      await expect(
        page.getByRole("heading", {
          name: "Administrator sign in",
        }),
      ).toBeVisible();

      await expect(
        page.getByRole("navigation", {
          name: "Main navigation",
        }),
      ).toHaveCount(0);

      const loggedOutRead =
        await page.request.get(LIST_PATH);

      expect(
        loggedOutRead.status(),
      ).toBe(401);

      const loggedOutDecision =
        await page.request.post(
          approvalEndpoint,
          {
            headers: mutationHeaders,
          },
        );

      expect(
        loggedOutDecision.status(),
      ).toBe(401);

      expect(pageErrors).toEqual([]);
    } finally {
      // Stop every launched agent even when
      // an assertion or browser operation fails.
      const cleanupResults =
        await Promise.allSettled(
          agents.map(
            (agent) => agent.stop(),
          ),
        );

      if (
        cleanupResults.some(
          (result) =>
            result.status === "rejected",
        )
      ) {
        throw new Error(
          "Unable to stop enrollment test agents",
        );
      }
    }
  },
);