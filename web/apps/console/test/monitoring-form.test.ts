
import {
  describe,
  expect,
  it,
} from "vitest";

import type {
  MonitoringCheckConfig,
} from "@rackos/api-client";

import {
  changeMonitoringDraftType,
  createMonitoringDraft,
  validateMonitoringDraft,
} from "../src/features/monitoring/monitoringForm";

const config: MonitoringCheckConfig = {
  name: "NAS HTTPS",

  type: "https",

  address: "192.168.1.10",

  port: 443,

  path: "/health",

  server_name: "nas.home.arpa",

  interval_seconds: 60,

  timeout_seconds: 5,
};

const validDraft =
  createMonitoringDraft(config);

describe("Monitoring configuration drafts", () => {
  it("initializes a new TCP configuration", () => {
    expect(
      createMonitoringDraft(),
    ).toEqual({
      name: "",
      type: "tcp",

      address: "",
      port: "",

      path: "",
      server_name: "",

      interval_seconds: "60",
      timeout_seconds: "5",
    });
  });

  it("preserves existing configuration values", () => {
    expect(
      validateMonitoringDraft(
        validDraft,
      ),
    ).toEqual({
      valid: true,
      config,
    });
  });

  it("clears HTTP and TLS fields when switching to TCP", () => {
    const draft =
      changeMonitoringDraftType(
        validDraft,
        "tcp",
      );

    expect(draft.path).toBe("");
    expect(draft.server_name).toBe("");

    // Protocol selection does not silently
    // replace the administrator's target port.
    expect(draft.port).toBe("443");

    expect(
      validateMonitoringDraft(draft),
    ).toEqual({
      valid: true,

      config: {
        ...config,

        type: "tcp",

        path: "",
        server_name: "",
      },
    });
  });

  it("clears TLS identity when switching to HTTP", () => {
    const draft =
      changeMonitoringDraftType(
        validDraft,
        "http",
      );

    expect(draft.path).toBe("/health");

    expect(
      draft.server_name,
    ).toBe("");

    expect(
      validateMonitoringDraft(draft).valid,
    ).toBe(true);
  });

  it("initializes an origin-relative path when switching from TCP", () => {
    const draft =
      changeMonitoringDraftType(
        createMonitoringDraft(),

        "https",
      );

    expect(draft.path).toBe("/");
    expect(draft.server_name).toBe("");
  });
});

describe("Monitoring configuration validation", () => {
  it.each([
    { port: "" },
    { port: "0" },
    { port: "65536" },
    { port: "0443" },
    { port: "443.0" },
    { port: "4.43e2" },
    { port: " 443" },
    { port: "443 " },
    { port: "443\n" },
    { port: "+443" },
    { port: "0x1bb" },
    { port: "NaN" },
    { port: "Infinity" },

    { interval_seconds: "29" },
    { interval_seconds: "86401" },
    { interval_seconds: "60.5" },

    { timeout_seconds: "0" },
    { timeout_seconds: "11" },
    { timeout_seconds: "05" },
  ])("rejects invalid numeric inputs %#", (fields) => {
    const result =
      validateMonitoringDraft({
        ...validDraft,
        ...fields,
      });

    expect(result.valid).toBe(false);
  });

  it.each([
    "127.0.0.1",
    "8.8.8.8",
    "localhost",
    "nas.home.arpa",
    "192.168.001.10",
    "192.168.1.10 ",
    "https://192.168.1.10",
    "192.168.1.10:443",
  ])("rejects invalid destinations %s", (address) => {
    expect(
      validateMonitoringDraft({
        ...validDraft,
        address,
      }).valid,
    ).toBe(false);
  });

  it.each([
    { name: "" },
    { name: " NAS" },
    { name: "NAS " },
    { name: "NAS\nServer" },
    { name: "é".repeat(65) },

    { path: "health" },
    { path: "//health" },
    { path: "/../health" },
    { path: "/health?token=value" },
    { path: "/health%20check" },

    { server_name: "NAS.home.arpa" },
    { server_name: "192.168.1.10" },
    { server_name: "nas.home.arpa." },
  ])("enforces shared configuration validation %#", (fields) => {
    expect(
      validateMonitoringDraft({
        ...validDraft,
        ...fields,
      }).valid,
    ).toBe(false);
  });

  it("supports target IP verification for HTTPS", () => {
    expect(
      validateMonitoringDraft({
        ...validDraft,

        server_name: "",
      }),
    ).toEqual({
      valid: true,

      config: {
        ...config,

        server_name: "",
      },
    });
  });

  it("accepts numeric boundary values", () => {
    expect(
      validateMonitoringDraft({
        ...validDraft,

        port: "65535",

        interval_seconds: "86400",

        timeout_seconds: "10",
      }).valid,
    ).toBe(true);

    expect(
      validateMonitoringDraft({
        ...validDraft,

        port: "1",

        interval_seconds: "30",

        timeout_seconds: "1",
      }).valid,
    ).toBe(true);
  });
});
