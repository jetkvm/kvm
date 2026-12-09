import { CLOUD_BACKWARDS_COMPATIBLE_VERSION, CLOUD_ENABLE_VERSIONED_UI } from "@/ui.config";
import { selectCloudUiVersion, versionedCloudPath } from "@/cloudVersion";
import { isOnDevice } from "@/main";

const BUNDLE_CHECK_TIMEOUT_MS = 5000;

let seenDeviceVersion: string | undefined;

async function isPublished(version: string): Promise<boolean> {
  const bundle = await fetch(`/v/${version}/`, {
    method: "HEAD",
    cache: "no-store",
    signal: AbortSignal.timeout(BUNDLE_CHECK_TIMEOUT_MS),
  });
  return bundle.ok;
}

export async function leaveForDeviceVersion(
  deviceVersion: unknown,
  isCurrent: () => boolean,
): Promise<boolean> {
  if (typeof deviceVersion !== "string" || deviceVersion === "") return false;

  if (isOnDevice) {
    const changed = seenDeviceVersion !== undefined && seenDeviceVersion !== deviceVersion;
    seenDeviceVersion = deviceVersion;
    if (changed) window.location.reload();
    return changed;
  }
  if (!CLOUD_ENABLE_VERSIONED_UI) return false;

  const version = selectCloudUiVersion(deviceVersion, CLOUD_BACKWARDS_COMPATIBLE_VERSION);
  if (!versionedCloudPath(window.location.pathname, version)) return false;

  const published = await isPublished(version).catch(() => false);
  if (!published || !isCurrent()) return false;

  const path = versionedCloudPath(window.location.pathname, version);
  if (!path) return false;
  window.location.replace(path + window.location.search + window.location.hash);
  return true;
}
