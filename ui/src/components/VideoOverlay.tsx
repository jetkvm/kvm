import { CursorIcon } from "@phosphor-icons/react/Cursor";
import { KeyboardIcon } from "@phosphor-icons/react/Keyboard";
import { SpeakerXIcon } from "@phosphor-icons/react/SpeakerX";
import { WarningIcon } from "@phosphor-icons/react/Warning";
import { motion, AnimatePresence } from "framer-motion";
import {
  type ComponentType,
  type ReactNode,
  useEffect,
  useState,
  useRef,
  useCallback,
} from "react";

import { useRTCStore, PostRebootAction } from "@/hooks/stores";
import { isOnDevice } from "@/main";
import { sleep, buildCloudUrl } from "@/utils";
import { getLocalVersion } from "@/utils/jsonrpc";
import { Button } from "@components/Button";
import { ScreenHeading, ScreenStatus, VideoScreen } from "@components/VideoScreen";
import { m } from "@localizations/messages.js";

const fade = {
  initial: { opacity: 0 },
  animate: { opacity: 1 },
  exit: { opacity: 0, transition: { duration: 0 } },
  transition: { duration: 0.2, ease: "easeOut" },
} as const;

export function LoadingConnectionOverlay({ show, text }: { show: boolean; text: string }) {
  return (
    <AnimatePresence>
      {show && (
        <motion.div className="h-full w-full" {...fade}>
          <VideoScreen>
            <ScreenStatus text={text} />
          </VideoScreen>
        </motion.div>
      )}
    </AnimatePresence>
  );
}

export function VideoPausedOverlay({
  show,
  title,
  description,
}: {
  show: boolean;
  title: string;
  description: string;
}) {
  return (
    <AnimatePresence>
      {show && (
        <motion.div className="absolute inset-0 z-10 h-full w-full" {...fade}>
          <VideoScreen>
            <ScreenHeading large busy title={title} description={description} />
          </VideoScreen>
        </motion.div>
      )}
    </AnimatePresence>
  );
}

export function VideoBanners({ children }: { children: ReactNode }) {
  return (
    <div className="pointer-events-none absolute inset-x-2 top-2 z-10 flex flex-col items-center gap-y-2">
      {children}
    </div>
  );
}

function VideoBanner({
  show,
  icon: Icon,
  text,
  action,
  testId,
  onAction,
}: {
  show: boolean;
  icon: ComponentType<{ className?: string; "aria-hidden"?: boolean }>;
  text: string;
  action: string;
  testId: string;
  onAction: () => void;
}) {
  return (
    <AnimatePresence>
      {show && (
        <motion.div
          className="pointer-events-auto flex max-w-full flex-wrap items-center justify-center gap-x-3 gap-y-2 rounded-lg bg-column py-1.5 pr-1.5 pl-3 shadow-panel"
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          transition={{ duration: 0.15 }}
          onKeyDown={event => event.stopPropagation()}
          onKeyUp={event => event.stopPropagation()}
        >
          <span role="status" className="flex items-center gap-2 text-xs text-ink-muted">
            <Icon aria-hidden className="size-4 shrink-0" />
            {text}
          </span>
          <Button
            type="button"
            size="XS"
            theme="light"
            text={action}
            data-testid={testId}
            onClick={onAction}
          />
        </motion.div>
      )}
    </AnimatePresence>
  );
}

export function AudioPermissionBanner({
  show,
  onEnableAudio,
}: {
  show: boolean;
  onEnableAudio: () => void;
}) {
  return (
    <VideoBanner
      show={show}
      icon={SpeakerXIcon}
      text={m.video_audio_permission_required()}
      action={m.audio_enable_title()}
      testId="enable-audio"
      onAction={onEnableAudio}
    />
  );
}

export function PointerLockBanner({
  show,
  keyboard,
  onLock,
}: {
  show: boolean;
  keyboard: boolean;
  onLock: () => void;
}) {
  return (
    <VideoBanner
      show={show}
      icon={keyboard ? KeyboardIcon : CursorIcon}
      text={keyboard ? m.video_keyboard_lock_banner() : m.video_pointer_lock_title()}
      action={m.video_pointer_lock_action()}
      testId="pointer-lock"
      onAction={onLock}
    />
  );
}

interface RebootingOverlayProps {
  readonly show: boolean;
  readonly postRebootAction: PostRebootAction;
  readonly deviceId?: string; // Required for cloud mode to build versioned URLs
}

// Peer states that show the connection dropped. A peer retired by a signaling
// close that will reconnect reports "connecting" (useWebSocketSignaling).
const DROPPED_PEER_STATES = ["disconnected", "closed", "failed", "connecting"];

export function RebootingOverlay({ show, postRebootAction, deviceId }: RebootingOverlayProps) {
  const { peerConnectionState } = useRTCStore();
  const [hasSeenDisconnect, setHasSeenDisconnect] = useState(
    DROPPED_PEER_STATES.includes(peerConnectionState ?? ""),
  );
  const [hasTimedOut, setHasTimedOut] = useState(false);
  const isCheckingRef = useRef(false);
  const abortControllerRef = useRef<AbortController | null>(null);

  // Detect connection drop (confirms reboot started)
  useEffect(() => {
    if (!show || hasSeenDisconnect) return;
    if (DROPPED_PEER_STATES.includes(peerConnectionState ?? "")) {
      console.log("hasSeenDisconnect", hasSeenDisconnect);
      setHasSeenDisconnect(true);
    }
  }, [show, peerConnectionState, hasSeenDisconnect]);

  // Timeout after 30 seconds
  useEffect(() => {
    if (!show) {
      setHasTimedOut(false);
      return;
    }
    const id = setTimeout(() => setHasTimedOut(true), 30_000);
    return () => clearTimeout(id);
  }, [show]);

  // Redirect helper - navigates and forces reload
  const redirectTo = useCallback(async (url: string) => {
    console.log("Redirecting to", url);
    window.location.href = url;
    await sleep(1000);
    window.location.reload();
  }, []);

  // Local mode: poll HTTP health endpoint
  useEffect(() => {
    if (!isOnDevice || !postRebootAction || !show || !hasSeenDisconnect) return;

    const checkHealth = async () => {
      if (isCheckingRef.current) return;

      abortControllerRef.current?.abort();
      const controller = new AbortController();
      abortControllerRef.current = controller;
      isCheckingRef.current = true;

      console.log("Checking post-reboot health endpoint:", postRebootAction.healthCheck);
      const timeout = setTimeout(() => controller.abort(), 2000);
      try {
        // URL constructor handles relative paths, protocol-relative URLs, and absolute URLs
        // Relative path → resolves against origin
        // new URL("/device/status", "http://192.168.1.77").href
        // // → "http://192.168.1.77/device/status"

        // // Protocol-relative URL → uses protocol from base, host from URL
        // new URL("//192.168.1.100/device/status", "http://192.168.1.77").href
        // // → "http://192.168.1.100/device/status"

        // // Fully qualified URL → base is ignored entirely
        // new URL("http://192.168.1.100/device/status", "http://192.168.1.77").href
        // // → "http://192.168.1.100/device/status"
        const healthUrl = new URL(postRebootAction.healthCheck, window.location.origin).href;
        const res = await fetch(healthUrl, { signal: controller.signal });
        if (res.ok) {
          clearInterval(intervalId);
          const targetUrl = new URL(postRebootAction.redirectTo, window.location.origin).href;
          await redirectTo(targetUrl);
        }
      } catch (err) {
        if (err instanceof Error && err.name !== "AbortError") {
          console.debug("Health check failed:", err.message);
        }
      } finally {
        clearTimeout(timeout);
        isCheckingRef.current = false;
      }
    };

    const intervalId = setInterval(checkHealth, 2000);
    checkHealth();

    return () => {
      clearInterval(intervalId);
      abortControllerRef.current?.abort();
      isCheckingRef.current = false;
    };
  }, [show, postRebootAction, hasSeenDisconnect, redirectTo]);

  // Cloud mode: wait for WebRTC reconnection via RPC, then redirect with versioned URL
  useEffect(() => {
    if (isOnDevice) return;
    if (!postRebootAction || !deviceId || !show || !hasSeenDisconnect) return;

    let cancelled = false;

    const waitForReconnectAndRedirect = async () => {
      if (isCheckingRef.current) return;
      isCheckingRef.current = true;

      try {
        const { appVersion, systemVersion, sku } = await getLocalVersion({
          attemptTimeoutMs: 2000,
        });

        if (cancelled) return;

        clearInterval(intervalId);
        // The JetKVM Mini's firmware is one image with no separate app. Its
        // cloud UI is published as <firmware version>-mini.
        const version = sku?.startsWith("jetkvm-mini") ? `${systemVersion}-mini` : appVersion;
        const targetUrl = buildCloudUrl(deviceId, version, postRebootAction.redirectTo);
        await redirectTo(targetUrl);
      } catch (err) {
        console.debug("Cloud reconnect check failed:", err);
        isCheckingRef.current = false;
      }
    };

    const intervalId = setInterval(waitForReconnectAndRedirect, 3000);
    waitForReconnectAndRedirect();

    return () => {
      cancelled = true;
      clearInterval(intervalId);
      isCheckingRef.current = false;
    };
  }, [show, postRebootAction, deviceId, hasSeenDisconnect, redirectTo]);

  return (
    <AnimatePresence>
      {show && (
        <motion.div className="h-full w-full" {...fade}>
          <VideoScreen>
            {hasTimedOut ? (
              <ScreenHeading
                large
                Icon={WarningIcon}
                title={m.video_overlay_reboot_unable_to_reconnect()}
                description={m.video_overlay_reboot_different_ip_message()}
              />
            ) : (
              <ScreenHeading
                large
                busy
                title={m.video_overlay_reboot_device_is_rebooting()}
                description={m.video_overlay_reboot_please_wait_message()}
              />
            )}
          </VideoScreen>
        </motion.div>
      )}
    </AnimatePresence>
  );
}
