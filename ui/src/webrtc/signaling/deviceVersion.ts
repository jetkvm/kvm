import { CLOUD_BACKWARDS_COMPATIBLE_VERSION, CLOUD_ENABLE_VERSIONED_UI } from "@/ui.config";
import { selectCloudUiVersion, versionedCloudPath } from "@/cloudVersion";
import { isOnDevice } from "@/main";

let seenDeviceVersion: string | undefined;

export async function leaveForDeviceVersion(deviceVersion: unknown): Promise<boolean> {
  if (typeof deviceVersion !== "string" || deviceVersion === "") return false;

  if (isOnDevice || !CLOUD_ENABLE_VERSIONED_UI) {
    const changed = seenDeviceVersion !== undefined && seenDeviceVersion !== deviceVersion;
    seenDeviceVersion = deviceVersion;
    if (changed) window.location.reload();
    return changed;
  }

  const version = selectCloudUiVersion(deviceVersion, CLOUD_BACKWARDS_COMPATIBLE_VERSION);
  const path = versionedCloudPath(window.location.pathname, version);
  if (!path) return false;

  const bundle = await fetch(`/v/${version}/`, { method: "HEAD", cache: "no-store" }).catch(
    () => null,
  );
  if (!bundle?.ok) return false;

  window.location.replace(path + window.location.search + window.location.hash);
  return true;
}
