import {
  lazy,
  Suspense,
} from "react";

import {
  Route,
  Routes,
} from "react-router";

import {
  AppLayout,
} from "./layouts/AppLayout";

import {
  DeviceLayout,
} from "./layouts/DeviceLayout";

import {
  PageState,
} from "./components/PageState";

import {
  OverviewPage,
} from "./pages/OverviewPage";

import {
  DevicesPage,
} from "./pages/DevicesPage";

import {
  DeviceOverviewPage,
} from "./pages/DeviceOverviewPage";

import {
  InventoryPage,
} from "./pages/InventoryPage";

import {
  EnrollmentsPage,
} from "./pages/EnrollmentsPage";

import {
  EnrollmentDetailPage,
} from "./pages/EnrollmentDetailPage";

import {
  SystemPage,
} from "./pages/SystemPage";

import {
  NotFoundPage,
} from "./pages/NotFoundPage";

import {
  MonitoringPage,
} from "./pages/MonitoringPage";

import {
  MonitoringDetailPage,
} from "./pages/MonitoringDetailPage";

import {
  MonitoringLayout,
} from "./layouts/MonitoringLayout";

import {
  MonitoringCreatePage,
} from "./pages/MonitoringCreatePage";

import {
  MonitoringEditPage,
} from "./pages/MonitoringEditPage";

import {
  ConnectorsPage,
} from "./pages/ConnectorsPage";

import {
  ConnectorMutationProvider,
} from "./features/connectors/ConnectorMutationProvider";

import {
  DiscoveryPage,
} from "./pages/DiscoveryPage";

const PerformancePage = lazy(
  () =>
    import("./pages/PerformancePage").then(
      (module) => ({
        default: module.PerformancePage,
      }),
    ),
);

export default function App() {
  return (
    <Routes>
      <Route
        element={
          <ConnectorMutationProvider>
            <AppLayout />
          </ConnectorMutationProvider>
        }
      >
        <Route
          index
          element={<OverviewPage />}
        />

        <Route
          path="devices"
          element={<DevicesPage />}
        />

        <Route
          path="devices/:deviceId"
          element={<DeviceLayout />}
        >
          <Route
            index
            element={<DeviceOverviewPage />}
          />

          <Route
            path="inventory"
            element={<InventoryPage />}
          />

          <Route
            path="performance"
            element={
              <Suspense
                fallback={
                  <PageState
                    title="Loading performance interface"
                    description="Preparing the performance monitoring components."
                    loading
                  />
                }
              >
                <PerformancePage />
              </Suspense>
            }
          />
        </Route>
          <Route
            path="monitoring"
            element={<MonitoringLayout />}
          >
            <Route
              index
              element={<MonitoringPage />}
            />

            <Route
              path="new"
              element={<MonitoringCreatePage />}
            />

            <Route
              path=":checkId"
              element={<MonitoringDetailPage />}
            />

            <Route
              path=":checkId/edit"
              element={<MonitoringEditPage />}
            />
          </Route>
          <Route
            path="connectors"
            element={<ConnectorsPage />}
          />

          <Route
            path="discovery"
            element={<DiscoveryPage />}
          />
          <Route
            path="enrollments"
            element={<EnrollmentsPage />}
          />

        <Route
          path="enrollments/:enrollmentId"
          element={<EnrollmentDetailPage />}
        />

        <Route
          path="system"
          element={<SystemPage />}
        />

        <Route
          path="*"
          element={<NotFoundPage />}
        />
      </Route>
    </Routes>
  );
}