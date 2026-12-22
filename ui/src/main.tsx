import { WarningIcon } from "@phosphor-icons/react/Warning";
import { lazy } from "react";
import ReactDOM from "react-dom/client";
import {
  createBrowserRouter,
  isRouteErrorResponse,
  Outlet,
  redirect,
  type RouteObject,
  RouterProvider,
  useRouteError,
} from "react-router";

import api, { localLoginPath } from "@/api";
import { unversionedCloudPath } from "@/cloudVersion";
import Notifications from "@/notifications";
import Root from "@/root";
import { initTestHooks } from "@/test/testHooks";
import { CLOUD_API, CLOUD_ENABLE_VERSIONED_UI, DEVICE_API } from "@/ui.config";
import Card from "@components/Card";
import EmptyCard from "@components/EmptyCard";
import NotFoundPage from "@components/NotFoundPage";
import { m } from "@localizations/messages.js";
import AdoptRoute from "@routes/adopt";
import DevicesRoute from "@routes/devices";
import DeviceRoute, { LocalDevice } from "@routes/devices.$id";
import DevicesIdDeregister from "@routes/devices.$id.deregister";
import DeviceIdRename from "@routes/devices.$id.rename";
import SettingsAccessIndexRoute from "@routes/devices.$id.settings.access._index";
import SetupRoute from "@routes/devices.$id.setup";
import WelcomeStepsRoute, {
  WelcomeCertificateRoute,
  WelcomeHttpsRoute,
  WelcomeNameRoute,
  WelcomeRemoteRoute,
  WelcomeUpdateRoute,
} from "@routes/devices.$id.welcome";
import LoginLocalRoute from "@routes/login-local";
import WelcomeRoute, { DeviceStatus, WelcomePasswordRoute } from "@routes/welcome-local";
const SignupRoute = lazy(() => import("@routes/signup"));
const LoginRoute = lazy(() => import("@routes/login"));
const DevicesAlreadyAdopted = lazy(() => import("@routes/devices.already-adopted"));
const OtherSessionRoute = lazy(() => import("@routes/devices.$id.other-session"));
const SettingsRoute = lazy(() => import("@routes/devices.$id.settings"));
const SettingsInputRoute = lazy(() => import("@routes/devices.$id.settings.input"));
const SettingsDeveloperRoute = lazy(() => import("@routes/devices.$id.settings.developer"));
const SettingsDeveloperSshRoute = lazy(() => import("@routes/devices.$id.settings.developer.ssh"));
const SettingsDeveloperVersionRoute = lazy(
  () => import("@routes/devices.$id.settings.developer.version"),
);
const SettingsHardwareRoute = lazy(() => import("@routes/devices.$id.settings.hardware"));
const SettingsUsbRoute = lazy(() => import("@routes/devices.$id.settings.usb"));
const SettingsVideoRoute = lazy(() => import("@routes/devices.$id.settings.video"));
const SettingsOsServicesRoute = lazy(() => import("@routes/devices.$id.settings.os-services"));
const SettingsAppearanceRoute = lazy(() => import("@routes/devices.$id.settings.appearance"));
const SettingsGeneralIndexRoute = lazy(() => import("@routes/devices.$id.settings.general._index"));
const SettingsNetworkRoute = lazy(() => import("@routes/devices.$id.settings.network"));
const SettingsAccessLocalAuthRoute = lazy(
  () => import("@routes/devices.$id.settings.access.local-auth"),
);
const SettingsAccessRemoteRoute = lazy(() => import("@routes/devices.$id.settings.access.remote"));
const SettingsAccessVncRoute = lazy(() => import("@routes/devices.$id.settings.access.vnc"));
const SettingsAccessNetbirdRoute = lazy(
  () => import("@routes/devices.$id.settings.access.netbird"),
);
const SettingsAccessTailscaleRoute = lazy(
  () => import("@routes/devices.$id.settings.access.tailscale"),
);
const SettingsAccessCloudRoute = lazy(() => import("@routes/devices.$id.settings.access.cloud"));
const SettingsAccessAgentsRoute = lazy(() => import("@routes/devices.$id.settings.access.agents"));
const SettingsMqttRoute = lazy(() => import("@routes/devices.$id.settings.mqtt"));
const SettingsAccessWireguardRoute = lazy(
  () => import("@routes/devices.$id.settings.access.wireguard"),
);
const SettingsMacrosRoute = lazy(() => import("@routes/devices.$id.settings.macros"));
const SettingsMacrosAddRoute = lazy(() => import("@routes/devices.$id.settings.macros.add"));
const SettingsMacrosEditRoute = lazy(() => import("@routes/devices.$id.settings.macros.edit"));
const SerialWebConsoleRoute = lazy(() => import("@routes/serial"));

export const isOnDevice = import.meta.env.MODE === "device";
export const isInCloud = !isOnDevice;

// Initialize E2E test hooks (safe to call in all environments)
initTestHooks();

export async function checkCloudAuth() {
  const res = await fetch(`${CLOUD_API}/me`, {
    mode: "cors",
    credentials: "include",
    headers: { "Content-Type": "application/json" },
  });

  if (res.status === 401) {
    throw redirect(`/login?returnTo=${window.location.href}`);
  }

  return await res.json();
}

export async function checkDeviceAuth() {
  const res = await api
    .GET(`${DEVICE_API}/device/status`)
    .then(res => res.json() as Promise<DeviceStatus>);

  if (!res.isSetup) throw redirect("/welcome");

  const deviceRes = await api.GET(`${DEVICE_API}/device`);
  if (deviceRes.status === 401) throw redirect(await localLoginPath(deviceRes));
  if (deviceRes.ok) {
    const device = (await deviceRes.json()) as LocalDevice;
    return { authMode: device.authMode };
  }

  throw new Error("Error fetching device");
}

export async function checkAuth() {
  return isOnDevice ? checkDeviceAuth() : checkCloudAuth();
}

let router: ReturnType<typeof createBrowserRouter>;

function Shell() {
  return (
    <>
      <Outlet />
      <Notifications max={2} />
    </>
  );
}

const getDeviceRoute = (r: Omit<RouteObject, "children" | "index">): RouteObject => ({
  element: <DeviceRoute />,
  loader: DeviceRoute.loader,
  ...r,
  children: [
    {
      path: "other-session",
      element: <OtherSessionRoute />,
    },
    ...(isOnDevice
      ? [
          {
            element: <WelcomeStepsRoute />,
            loader: WelcomeStepsRoute.loader,
            children: [
              { path: "welcome/name", element: <WelcomeNameRoute /> },
              { path: "welcome/remote", element: <WelcomeRemoteRoute /> },
              { path: "welcome/https", element: <WelcomeHttpsRoute /> },
              { path: "welcome/certificate", element: <WelcomeCertificateRoute /> },
              { path: "welcome/update", element: <WelcomeUpdateRoute /> },
            ],
          },
        ]
      : []),
    {
      path: "settings",
      element: <SettingsRoute />,
      children: [
        {
          index: true,
          element: null,
        },
        {
          path: "general",
          children: [
            {
              index: true,
              element: <SettingsGeneralIndexRoute />,
            },
            // was previously only present on device routes
            {
              path: "reboot",
              element: <SettingsGeneralIndexRoute confirmReboot />,
            },
            {
              path: "update",
              element: <SettingsGeneralIndexRoute checkForUpdates />,
            },
          ],
        },
        {
          path: "input",
          element: <SettingsInputRoute />,
        },
        {
          path: "developer",
          children: [
            {
              index: true,
              element: <SettingsDeveloperRoute />,
            },
            {
              path: "ssh",
              element: <SettingsDeveloperSshRoute />,
            },
            {
              path: "version",
              element: <SettingsDeveloperVersionRoute />,
            },
          ],
        },
        {
          path: "hardware",
          element: <SettingsHardwareRoute />,
        },
        {
          path: "usb",
          element: <SettingsUsbRoute />,
        },
        {
          path: "network",
          element: <SettingsNetworkRoute />,
        },
        {
          path: "mqtt",
          element: <SettingsMqttRoute />,
        },
        {
          path: "access",
          children: [
            {
              index: true,
              element: <SettingsAccessIndexRoute />,
              loader: SettingsAccessIndexRoute.loader,
            },
            {
              path: "local-auth",
              element: <SettingsAccessLocalAuthRoute />,
            },
            {
              path: "tailscale",
              element: <SettingsAccessTailscaleRoute />,
            },
            {
              path: "remote",
              element: <SettingsAccessRemoteRoute />,
            },
            {
              path: "netbird",
              element: <SettingsAccessNetbirdRoute />,
            },
            {
              path: "wireguard",
              element: <SettingsAccessWireguardRoute />,
            },
            {
              path: "vnc",
              element: <SettingsAccessVncRoute />,
            },
            {
              path: "agents",
              element: <SettingsAccessAgentsRoute />,
            },
            {
              path: "cloud",
              element: <SettingsAccessCloudRoute />,
            },
          ],
        },
        {
          path: "video",
          element: <SettingsVideoRoute />,
        },
        {
          path: "os-services",
          element: <SettingsOsServicesRoute />,
        },
        {
          path: "appearance",
          element: <SettingsAppearanceRoute />,
        },
        {
          path: "macros",
          children: [
            {
              index: true,
              element: <SettingsMacrosRoute />,
            },
            {
              path: "add",
              element: <SettingsMacrosAddRoute />,
            },
            {
              path: ":macroId/edit",
              element: <SettingsMacrosEditRoute />,
            },
          ],
        },
      ],
    },
  ],
});

const devRoutes: RouteObject[] = import.meta.env.DEV
  ? [
      {
        path: "/lab/*",
        lazy: async () => ({ Component: (await import("@/lab/LabShell")).default }),
      },
      {
        path: "/lab-case",
        lazy: async () => ({ Component: (await import("@/lab/LabFrame")).default }),
      },
      { path: "/login", lazy: async () => (await import("@/lab/cloud")).login },
      { path: "/signup", lazy: async () => (await import("@/lab/cloud")).signup },
      {
        path: "/devices",
        lazy: async () => (await import("@/lab/cloud")).devices,
        children: [
          { path: ":id/rename", lazy: async () => (await import("@/lab/cloud")).rename },
          { path: ":id/deregister", lazy: async () => (await import("@/lab/cloud")).deregister },
        ],
      },
      {
        path: "/devices/already-adopted",
        lazy: async () => (await import("@/lab/cloud")).alreadyAdopted,
      },
      { path: "/devices/:id", lazy: async () => (await import("@/lab/cloud")).connect },
      { path: "/devices/:id/setup", lazy: async () => (await import("@/lab/cloud")).setup },
      {
        path: "/playground",
        lazy: async () => ({
          Component: (await import("@routes/playground")).default,
        }),
      },
      {
        path: "/playground/agent",
        lazy: async () => ({ Component: (await import("@routes/playground.agent")).default }),
      },
      {
        path: "/playground/media",
        lazy: async () => ({ Component: (await import("@routes/playground.media")).default }),
      },
      {
        path: "/playground/https",
        lazy: async () => ({ Component: (await import("@routes/playground.https")).default }),
      },
    ]
  : [];

if (isOnDevice) {
  router = createBrowserRouter([
    {
      element: <Shell />,
      HydrateFallback: () => null,
      children: [
        ...devRoutes,
        {
          path: "/welcome",
          element: <WelcomeRoute />,
          loader: WelcomeRoute.loader,
        },
        {
          path: "/welcome/password",
          element: <WelcomePasswordRoute />,
          action: WelcomePasswordRoute.action,
          loader: WelcomePasswordRoute.loader,
        },
        {
          path: "/login-local",
          element: <LoginLocalRoute />,
          action: LoginLocalRoute.action,
          loader: LoginLocalRoute.loader,
        },
        getDeviceRoute({
          path: "/",
          errorElement: <ErrorBoundary />,
        }),
        {
          path: "/serial",
          element: <SerialWebConsoleRoute />,
          loader: async () => {
            await checkDeviceAuth();
            return null;
          },
          errorElement: <ErrorBoundary />,
        },
        {
          path: "/adopt",
          element: <AdoptRoute />,
          loader: AdoptRoute.loader,
          errorElement: <ErrorBoundary />,
        },
      ],
    },
  ]);
} else {
  const routeObjects: RouteObject[] = [
    {
      element: <Shell />,
      HydrateFallback: () => null,
      errorElement: <ErrorBoundary />,
      children: [
        { path: "signup", element: <SignupRoute /> },
        { path: "login", element: <LoginRoute /> },
        {
          path: "/",
          element: <Root />,
          children: [
            {
              index: true,
              loader: async () => {
                await checkAuth();
                return redirect(`/devices`);
              },
            },
            {
              path: "devices/:id/setup",
              element: <SetupRoute />,
              action: SetupRoute.action,
              loader: SetupRoute.loader,
            },
            {
              path: "devices/already-adopted",
              element: <DevicesAlreadyAdopted />,
            },
            getDeviceRoute({
              path: "devices/:id",
            }),
            {
              path: "devices",
              element: <DevicesRoute />,
              loader: DevicesRoute.loader,
              children: [
                {
                  path: ":id/rename",
                  element: <DeviceIdRename />,
                  action: DeviceIdRename.action,
                },
                {
                  path: ":id/deregister",
                  element: <DevicesIdDeregister />,
                  action: DevicesIdDeregister.action,
                },
              ],
            },
          ],
        },
      ],
    },
  ];

  // if versioned UI is not enabled, we need to add a route that redirects to the non-versioned route
  if (!CLOUD_ENABLE_VERSIONED_UI) {
    routeObjects.unshift({
      path: "v/:version/*",
      element: <Root />,
      loader: async ({ params }) => {
        throw redirect(unversionedCloudPath(params["*"]));
      },
    });
  }

  router = createBrowserRouter(routeObjects, {
    basename: import.meta.env.BASE_URL,
  });
}

ReactDOM.createRoot(document.getElementById("root")!).render(<RouterProvider router={router} />);

// eslint-disable-next-line react-refresh/only-export-components
function ErrorBoundary() {
  const error = useRouteError();
  if (isRouteErrorResponse(error)) {
    if (error.status === 404) return <NotFoundPage />;
  }

  const getErrorMessage = (err: unknown): string | null => {
    // If it's a route error response, try to read a string at err.data.error.message or err.data.error safely
    if (isRouteErrorResponse(err)) {
      const data = (err as { data?: unknown }).data;
      if (data && typeof data === "object") {
        const maybeError = (data as Record<string, unknown>)["error"];
        if (maybeError) {
          if (typeof maybeError === "object") {
            const msg = (maybeError as Record<string, unknown>)["message"];
            if (typeof msg === "string") return msg;
          } else if (typeof maybeError === "string") {
            return maybeError;
          }
        }
      }
    }

    // Fallback: check plain object message property
    if (err && typeof err === "object") {
      const maybeMsg = (err as Record<string, unknown>)["message"];
      if (typeof maybeMsg === "string") return maybeMsg;
    }

    return null;
  };

  const errorMessage = getErrorMessage(error);

  return (
    <div className="h-full w-full">
      <div className="flex h-full items-center justify-center">
        <div className="w-full max-w-2xl">
          <EmptyCard
            IconElm={WarningIcon}
            headline={m.oh_no()}
            description={m.something_went_wrong()}
            BtnElm={
              errorMessage && (
                <Card>
                  <div className="flex items-center font-mono">
                    <div className="flex p-2 text-ink">
                      <span className="text-sm">{errorMessage}</span>
                    </div>
                  </div>
                </Card>
              )
            }
          />
        </div>
      </div>
    </div>
  );
}
