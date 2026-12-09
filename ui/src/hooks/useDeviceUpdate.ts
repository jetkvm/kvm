import { useCallback, useEffect, useRef, useState } from "react";
import { useLocation, useSearchParams } from "react-router";

import type { UpdatePart } from "@components/UpdatingStatusCard";
import { type OtaState, useDeviceStore, useUpdateStore } from "@hooks/stores";
import { useJsonRpc } from "@hooks/useJsonRpc";
import { sleep } from "@/utils";
import {
  checkUpdateComponents,
  getUpdateStatus,
  type SystemVersionInfo,
  type UpdateComponents,
} from "@/utils/jsonrpc";
import { m } from "@localizations/messages.js";

export type UpdateView =
  | "idle"
  | "checking"
  | "upToDate"
  | "available"
  | "updating"
  | "updated"
  | "failed";
type Part = "system" | "app";

const WEIGHTS: Record<Part, [number, number, number]> = {
  app: [0.55, 0.54, 0.01],
  system: [0.1, 0.1, 0.8],
};

function partProgress(otaState: OtaState, part: Part): UpdatePart {
  const [download, verification, install] = WEIGHTS[part];
  const progress = Math.round(
    Math.min(
      (otaState[`${part}DownloadProgress`] || 0) * 100 * download +
        (otaState[`${part}VerificationProgress`] || 0) * 100 * verification +
        (otaState[`${part}UpdateProgress`] || 0) * 100 * install,
      100,
    ),
  );
  const update_type =
    part === "system" ? m.general_update_system_type() : m.general_update_application_type();
  let status = m.general_update_status_awaiting_reboot();
  if (!otaState.metadataFetchedAt) status = m.general_update_status_fetching();
  else if (!otaState[`${part}DownloadFinishedAt`])
    status = m.general_update_status_downloading({ update_type });
  else if (!otaState[`${part}VerifiedAt`])
    status = m.general_update_status_verifying({ update_type });
  else if (!otaState[`${part}UpdatedAt`])
    status = m.general_update_status_installing({ update_type });

  return {
    pending: otaState[`${part}UpdatePending`],
    status,
    progress,
    complete: Boolean(otaState[`${part}UpdatedAt`]),
  };
}

function errorReason(error: unknown): string {
  if (error && typeof error === "object") {
    const { data, message } = error as { data?: unknown; message?: unknown };
    if (typeof data === "string" && data) return data;
    if (typeof message === "string" && message) return message;
  }
  return m.unknown_error();
}

export function useDeviceUpdate(checkOnOpen: boolean, preRelease?: boolean) {
  const { send } = useJsonRpc();
  const location = useLocation();
  const [searchParams] = useSearchParams();
  const otaState = useUpdateStore(state => state.otaState);
  const setUpdateAvailable = useUpdateStore(state => state.setUpdateAvailable);
  const { appVersion, systemVersion, setAppVersion, setSystemVersion } = useDeviceStore();

  const customApp = searchParams.get("custom_app_version") || undefined;
  const customSystem = searchParams.get("custom_system_version") || undefined;
  const resetConfig = searchParams.get("reset_config") === "true";
  const custom = customApp !== undefined || customSystem !== undefined;
  const updated = Boolean((location.state as { updateSuccess?: boolean } | null)?.updateSuccess);

  const [view, setView] = useState<UpdateView>(() => {
    if (otaState.updating) return "updating";
    if (otaState.error) return "failed";
    return updated ? "updated" : "idle";
  });
  const [info, setInfo] = useState<SystemVersionInfo | null>(null);
  const [checkError, setCheckError] = useState<string | null>(null);
  const attempt = useRef(0);
  const initialView = useRef(view);

  const check = useCallback(() => {
    const id = ++attempt.current;
    setCheckError(null);
    setView("checking");
    const components: UpdateComponents = {};
    if (customApp) components.app = customApp;
    if (customSystem) components.system = customSystem;
    const request = custom ? checkUpdateComponents({ components }, false) : getUpdateStatus();
    Promise.all([request, sleep(400)])
      .then(([result]) => {
        if (attempt.current !== id) return;
        setAppVersion(result.local.appVersion ?? "");
        setSystemVersion(result.local.systemVersion);
        setInfo(result);
        if (!custom) setUpdateAvailable(result.systemUpdateAvailable || result.appUpdateAvailable);
        setView(
          custom || result.systemUpdateAvailable || result.appUpdateAvailable
            ? "available"
            : "upToDate",
        );
      })
      .catch((error: unknown) => {
        if (attempt.current !== id) return;
        setCheckError(errorReason(error));
        setView("failed");
      });
  }, [custom, customApp, customSystem, setAppVersion, setSystemVersion, setUpdateAvailable]);

  useEffect(() => {
    if (checkOnOpen && initialView.current === "idle") check();
  }, [checkOnOpen, check]);

  useEffect(() => {
    const attempts = attempt;
    return () => {
      attempts.current++;
    };
  }, []);

  const checkedChannel = useRef(preRelease);
  useEffect(() => {
    if (checkedChannel.current === preRelease) return;
    checkedChannel.current = preRelease;
    if (view === "available" || view === "upToDate" || view === "checking") check();
  }, [preRelease, view, check]);

  useEffect(() => {
    if (!otaState.updating && !otaState.error) return;
    attempt.current++;
    setView(otaState.updating ? "updating" : "failed");
  }, [otaState.updating, otaState.error]);

  const start = () => {
    setView("updating");
    if (!custom) {
      send("tryUpdate", {});
      return;
    }
    const components: UpdateComponents = {};
    if (customApp !== undefined) components.app = info?.remote?.appVersion;
    if (customSystem !== undefined) components.system = info?.remote?.systemVersion;
    send("tryUpdateComponents", { params: { components }, includePreRelease: false, resetConfig });
  };

  const offered = view === "available" ? info : null;
  const nextApp =
    offered && (offered.appUpdateAvailable || customApp !== undefined)
      ? offered.remote?.appVersion
      : undefined;
  const nextSystem =
    offered && (offered.systemUpdateAvailable || customSystem !== undefined)
      ? offered.remote?.systemVersion
      : undefined;
  const parts = [
    {
      label: m.general_update_system_update_title(),
      id: "system",
      part: partProgress(otaState, "system"),
    },
    { label: m.general_update_app_update_title(), id: "app", part: partProgress(otaState, "app") },
  ].filter(({ part }) => part.pending);
  const rebooting = parts.length > 0 && parts.every(({ part }) => part.complete);

  return {
    view,
    check,
    start,
    checkError,
    otaState,
    appVersion,
    systemVersion,
    nextApp,
    nextSystem,
    offered,
    parts,
    rebooting,
  };
}
