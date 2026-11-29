import {
  StrictMode,
} from "react";

import {
  createRoot,
} from "react-dom/client";

import {
  BrowserRouter,
} from "react-router";

import {
  api,
} from "./app/services";

import {
  ErrorBoundary,
} from "./components/ErrorBoundary";

import {
  ActivityTracker,
  AuthBoundary,
  AuthProvider,
  SessionLifecycle,
} from "./features/auth";

import App from "./App";

import "./styles/index.css";

const container =
  document.getElementById("root");

if (!container) {
  throw new Error(
    "RackOS application root was not found",
  );
}

createRoot(container).render(
  <StrictMode>
    <ErrorBoundary>
      <BrowserRouter>
        <AuthProvider client={api}>
          <SessionLifecycle />

          <ActivityTracker />

          <AuthBoundary>
            <App />
          </AuthBoundary>
        </AuthProvider>
      </BrowserRouter>
    </ErrorBoundary>
  </StrictMode>,
);