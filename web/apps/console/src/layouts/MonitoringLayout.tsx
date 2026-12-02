
import {
  Outlet,
} from "react-router";

import {
  MonitoringMutationNotice,
} from "../features/monitoring/MonitoringMutationNotice";

export function MonitoringLayout() {
  return (
    <>
      <MonitoringMutationNotice />

      <Outlet />
    </>
  );
}
