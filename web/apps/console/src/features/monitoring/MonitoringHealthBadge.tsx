
import type {
  MonitoringHealthState,
} from "@rackos/api-client";

import {
  monitoringHealthLabels,
} from "./monitoringPresentation";

interface MonitoringHealthBadgeProps {
  state: MonitoringHealthState;
}

const badgeClasses:
  Record<MonitoringHealthState, string> = {
    healthy:
      "bg-rack-success/10 text-rack-success",

    unhealthy:
      "bg-rack-danger/10 text-rack-danger",

    unknown:
      "bg-rack-warning/10 text-rack-warning",

    disabled:
      "bg-rack-background text-rack-muted",
  };

const indicatorClasses:
  Record<MonitoringHealthState, string> = {
    healthy: "bg-rack-success",
    unhealthy: "bg-rack-danger",
    unknown: "bg-rack-warning",
    disabled: "bg-rack-muted",
  };

export function MonitoringHealthBadge({
  state,
}: MonitoringHealthBadgeProps) {
  return (
    <span
      className={[
        "inline-flex w-fit items-center gap-2",
        "rounded-full px-2.5 py-1",
        "text-xs font-medium",
        badgeClasses[state],
      ].join(" ")}
    >
      <span
        aria-hidden="true"
        className={[
          "h-1.5 w-1.5 shrink-0 rounded-full",
          indicatorClasses[state],
        ].join(" ")}
      />

      {monitoringHealthLabels[state]}
    </span>
  );
}
