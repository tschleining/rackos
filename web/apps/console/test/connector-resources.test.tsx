// @vitest-environment jsdom

import {
  cleanup,
  fireEvent,
  render,
  screen,
} from "@testing-library/react";

import {
  afterEach,
  describe,
  expect,
  it,
} from "vitest";

import type {
  ConnectorObservation,
  ConnectorResource,
} from "@rackos/api-client";

import {
  ConnectorResources,
} from "../src/features/connectors/ConnectorResources";

const node: ConnectorResource = {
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

    uptime_seconds: "90000",
  },
};

const vm: ConnectorResource = {
  ...node,

  kind: "virtual_machine",
  external_id: "100",
  name: "docker-host",
  state: "running",
  node_id: "pve01",

  measurements: {
    ...node.measurements,
    cpu_utilization: 0.10,
    cpu_count: "4",
  },
};

const collection = {
  connector_id:
    "00000000-0000-4000-8000-000000000001",

  revision: "3",
  sequence: "9007199254740993",

  started_at: "2026-12-02T12:01:00Z",
  completed_at: "2026-12-02T12:01:00.050Z",

  duration_millis: 50,
  classification: "success" as const,
  resource_count: 2,
};

const connector: ConnectorObservation = {
  id: collection.connector_id,
  revision: "3",

  name: "Proxmox Homelab",
  type: "proxmox",

  address: "192.168.1.10",
  port: 8006,
  server_name: "pve.home.arpa",

  interval_seconds: 60,
  timeout_seconds: 15,

  enabled: true,

  credentials_provisioned: true,
  credential_generation: "1",

  created_at: "2026-12-02T12:00:00Z",
  updated_at: "2026-12-02T12:00:30Z",

  availability: "available",
  freshness: "fresh",

  latest_collection: collection,

  snapshot: {
    collection,
    resources: [node, vm],
  },
};

afterEach(cleanup);

describe("Connector resource presentation", () => {
  it("displays normalized resource measurements", () => {
    render(
      <ConnectorResources
        connector={connector}
      />,
    );

    expect(
      screen.getByText("docker-host"),
    ).toBeTruthy();

    expect(
      screen.getByText("25%"),
    ).toBeTruthy();

    expect(
      screen.getByText("8 CPUs"),
    ).toBeTruthy();

    expect(
      screen.getAllByText(
        "8 GiB / 16 GiB",
      ).length,
    ).toBeGreaterThan(0);

    expect(
      screen.getAllByText("1d 1h").length,
    ).toBeGreaterThan(0);
  });

  it("filters resources by kind", () => {
    render(
      <ConnectorResources
        connector={connector}
      />,
    );

    fireEvent.change(
      screen.getByLabelText("Resource type"),
      {
        target: {
          value: "node",
        },
      },
    );

    expect(
      screen.queryByText("docker-host"),
    ).toBeNull();

    expect(
      screen.getByText(
        "Showing 1 of 2 resources",
      ),
    ).toBeTruthy();
  });

  it("searches resource names", () => {
    render(
      <ConnectorResources
        connector={connector}
      />,
    );

    fireEvent.change(
      screen.getByLabelText("Search resources"),
      {
        target: {
          value: "DOCKER",
        },
      },
    );

    expect(
      screen.getByText("docker-host"),
    ).toBeTruthy();

    expect(
      screen.getByText(
        "Showing 1 of 2 resources",
      ),
    ).toBeTruthy();
  });

  it("identifies stale snapshots", () => {
    render(
      <ConnectorResources
        connector={{
          ...connector,
          freshness: "stale",
        }}
      />,
    );

    expect(
      screen.getByText(
        /Showing last known resources/,
      ),
    ).toBeTruthy();

    expect(
      screen.getByText("docker-host"),
    ).toBeTruthy();
  });

  it("identifies outdated appliance information", () => {
    render(
      <ConnectorResources
        connector={connector}
        outdated
      />,
    );

    expect(
      screen.getByText(
        /appliance information could not be refreshed/,
      ),
    ).toBeTruthy();
  });

  it("distinguishes absent snapshots", () => {
    render(
      <ConnectorResources
        connector={{
          ...connector,
          availability: "unknown",
          freshness: "none",
          latest_collection: null,
          snapshot: null,
        }}
      />,
    );

    expect(
      screen.getByText(
        "No resource snapshot",
      ),
    ).toBeTruthy();
  });
});