import { KeyboardOffIcon } from "@solar-icons/react/linear/keyboard-off";
import { AnimatePresence, motion } from "framer-motion";
import {
  type ReactNode,
  useCallback,
  useEffect,
  useEffectEvent,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useResizeObserver } from "usehooks-ts";

import { cx } from "@/cva.config";
import type { CardAction, Diagnosis } from "@/diagnosis/diagnose";
import { useDiagnosisStore } from "@/diagnosis/store";
import { useEdidSweep } from "@/diagnosis/useEdidSweep";
import { eventKeyCode, isEditableTarget, keys, lendFocus } from "@/keyboardMappings";
import { isOnDevice } from "@/main";
import notifications from "@/notifications";
import { isMac, isWindows } from "@/utils";
import Actionbar from "@components/ActionBar";
import AgentVideoOverlay from "@components/AgentVideoOverlay";
import DiagnosisCard from "@components/DiagnosisCard";
import InfoBar from "@components/InfoBar";
import { InputLockDialog } from "@components/InputLockDialog";
import MacroBar from "@components/MacroBar";
import OcrOverlay from "@components/OcrOverlay";
import TypingField from "@components/TypingField";
import {
  AudioPermissionBanner,
  LoadingConnectionOverlay,
  PointerLockBanner,
  VideoBanners,
  VideoPausedOverlay,
} from "@components/VideoOverlay";
import VideoTouch from "@components/VideoTouch";
import VirtualKeyboard from "@components/VirtualKeyboard";
import { listenForMouseMotion } from "@hooks/mouseMotion";
import {
  RpcVideoState,
  agentWatching,
  useAgentStore,
  useCapability,
  useHidStore,
  useMouseMode,
  useMouseStore,
  useRTCStore,
  useSettingsStore,
  useStorageDownloadStore,
  useUiStore,
  useUpdateStore,
  useVideoStore,
} from "@hooks/stores";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import { useDevicePixelRatio } from "@hooks/useDevicePixelRatio";
import useGuestClipboard, { takesClipboardChord } from "@hooks/useGuestClipboard";
import useGuestFileDrop from "@hooks/useGuestFileDrop";
import { useHostMediaStore } from "@hooks/useHostMedia";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import useKeyboard from "@hooks/useKeyboard";
import useKeyboardLayout from "@hooks/useKeyboardLayout";
import useMouse, { type MouseMotion } from "@hooks/useMouse";
import usePhoneLayout from "@hooks/usePhoneLayout";
import usePictureSchedule from "@hooks/usePictureSchedule";
import useTypeByCharacter from "@hooks/useTypeByCharacter";
import { m } from "@localizations/messages.js";

const pointerLockOfferMs = 5000;
const initialHdmiErrorGraceMs = 2500;
// The device owns the switch between HDMI capture and OS Services video
// and reports a switching source until the new path has a stable signal
// (or its own give-up). Its worst case is ~38 s (parking wait + teardown +
// 30 s give-up); this longer timeout is only a safety net for a resolution
// event that never reached this client.
const sourceSwitchTimeoutMs = 45_000;

const RESTORE_TIMEOUT_MS = 15_000;

const settingsPages = {
  update: "/settings/general/update",
  restart: "/settings/general/reboot",
  videoSettings: "/settings/video",
};

export default function WebRTCVideo({
  screen,
  onRetryConnection,
  deviceName,
  barLead,
  barTrail,
  typingField,
  pasteField,
}: {
  screen: ReactNode;
  onRetryConnection: () => void;
  deviceName?: string | null;
  barLead?: ReactNode;
  barTrail?: ReactNode;
  typingField: HTMLTextAreaElement | null;
  pasteField: HTMLTextAreaElement | null;
}) {
  // Video and stream related refs and states
  const videoElm = useRef<HTMLVideoElement>(null);
  const audioElm = useRef<HTMLAudioElement>(null);
  const fullscreenContainerRef = useRef<HTMLDivElement>(null);
  const overlaysRef = useRef<HTMLDivElement>(null);
  const { mediaStream, mediaStreamTrackVersion, peerConnectionState } = useRTCStore();
  const isVirtualKeyboardEnabled = useHidStore(state => state.isVirtualKeyboardEnabled);
  const isPhone = usePhoneLayout();
  const [isPlaying, setIsPlaying] = useState(false);
  const [audioAutoplayBlocked, setAudioAutoplayBlocked] = useState(false);
  const audioEnabled = useHostMediaStore(s => s.speakerSound === true);
  const [isPointerLockActive, setIsPointerLockActive] = useState(false);
  const [isKeyboardLockActive, setIsKeyboardLockActive] = useState(false);
  const [isFullscreen, setIsFullscreen] = useState(false);
  const keyboardLockedRef = useRef(false);
  const fullscreenPendingRef = useRef(false);
  const pointerLockAnnouncedRef = useRef(false);

  const { send: sendRpc } = useJsonRpc();

  const hasRelativeMouse = useMouseStore(s => s.mice.relative);
  const isPointerLockPossible =
    hasRelativeMouse &&
    "requestPointerLock" in Element.prototype &&
    window.matchMedia("(any-pointer: fine)").matches;

  // Store hooks
  const settings = useSettingsStore();
  const mouseMode = useMouseMode();
  const { handleKeyPress, resetKeyboardState, releaseHeldKey, releaseHeldKeys, typeText } =
    useKeyboard();
  const watching = useAgentStore(agentWatching);
  const dragInProgressRef = useRef(false);
  const {
    getRelMouseMoveHandler,
    getAbsMouseMoveHandler,
    getMouseWheelHandler,
    scrollBy,
    resetMousePosition,
    releaseRelMouseButtons,
  } = useMouse();
  const {
    setClientSize: setVideoClientSize,
    setSize: setVideoSize,
    width: videoWidth,
    height: videoHeight,
    clientWidth: videoClientWidth,
    clientHeight: videoClientHeight,
    hdmiState,
    videoSource,
    applyVideoState,
    setVideoElement,
    setContainerElement,
  } = useVideoStore();

  // Video enhancement settings
  const { videoSaturation, videoBrightness, videoContrast, videoScaling } = useSettingsStore();
  const devicePixelRatio = useDevicePixelRatio();

  // OCR mode
  const { isOcrMode, setPendingPasteText } = useUiStore();
  const { osServices, guestClipboard, pasteViaGuest, copyFromGuest } = useGuestClipboard();
  // Files dragged from the desktop onto the video go to the remote host.
  useGuestFileDrop(videoElm);

  // RTC related states
  const { peerConnection } = useRTCStore();

  // HDMI and UI states
  const isVideoLoading = !isPlaying;
  // Only a device with OS Services switches the video source.
  const isSourceSwitching =
    osServices && (videoSource === "switching_to_guest" || videoSource === "switching_to_physical");
  const [sourceSwitchTimedOut, setSourceSwitchTimedOut] = useState(false);
  const showSourceSwitchOverlay = isSourceSwitching && !sourceSwitchTimedOut;
  const rawHdmiError = ["no_lock", "no_signal", "out_of_range"].includes(hdmiState);
  const [isInitialHdmiErrorGraceActive, setIsInitialHdmiErrorGraceActive] = useState(false);
  const hdmiError = rawHdmiError && !isInitialHdmiErrorGraceActive;

  // A device without video_during_update pauses the stream once the
  // firmware download starts (systemUpdatePending) until it reboots.
  const videoDuringUpdate = useCapability("video_during_update");
  const { otaState } = useUpdateStore();
  const updatePausesVideo = !videoDuringUpdate && otaState.updating && otaState.systemUpdatePending;
  // A device with removable storage also pauses the stream while it
  // downloads a file to its TF card, such as the OS Services installer, so
  // the transfer gets the link.
  const downloadPausesVideo = useStorageDownloadStore(
    state => state.download?.state === "downloading" && state.download.videoPaused,
  );

  const liveDiagnosis = useDiagnosisStore(state => state.diagnosis);
  const sweepTitle = useDiagnosisStore(state => state.sweepTitle);
  const [restoringEdid, setRestoringEdid] = useState(false);
  const restoreAttempt = useRef(0);
  const startEdidSweep = useEdidSweep();
  const sweepDiagnosis = useDiagnosisStore(state => state.sweepDiagnosis);
  const diagnosis: Diagnosis = sweepDiagnosis ?? liveDiagnosis;
  const { navigateTo } = useDeviceUiNavigation();
  const setDisableVideoFocusTrap = useUiStore(state => state.setDisableVideoFocusTrap);
  const setPlayError = useDiagnosisStore(state => state.setPlayError);
  const edidChanged = useDiagnosisStore(state => state.edidChanged);
  const heldByKvm = showSourceSwitchOverlay || updatePausesVideo || downloadPausesVideo;
  const setHeld = useDiagnosisStore(state => state.setHeld);
  useEffect(() => setHeld(heldByKvm), [heldByKvm, setHeld]);
  const showDiagnosis =
    !screen && diagnosis.status !== "ok" && (diagnosis.question <= 5 || !heldByKvm);
  const shownDiagnosis = useRef(diagnosis);
  if (showDiagnosis) shownDiagnosis.current = diagnosis;
  const diagnosisRef = useRef<HTMLDivElement>(null);

  // Video-related
  const handleResize = useCallback(
    ({ width, height }: { width: number | undefined; height: number | undefined }) => {
      if (!videoElm.current) return;
      // Do something with width and height, e.g.:
      setVideoClientSize(width || 0, height || 0);
      setVideoSize(videoElm.current.videoWidth, videoElm.current.videoHeight);
    },
    [setVideoClientSize, setVideoSize],
  );

  // AltGr Fix for Windows Clients
  const altGrSyntheticThresholdMs = 3;
  const isWindowsClient = useMemo(() => isWindows(), []);
  const isMacClient = useMemo(() => isMac(), []);
  // Local DOM state only, not the remote host's LED state. Retain it across
  // blur/reset and callback replacement so a trailing keyup cannot toggle twice.
  const lastCapsLockStateRef = useRef<boolean | null>(null);
  const lastCapsLockEventTypeRef = useRef<string | null>(null);
  const capsLockObservationInterruptedRef = useRef(false);
  const keyboardLayout = useKeyboardLayout();
  const [fullscreenField, setFullscreenField] = useState<HTMLTextAreaElement | null>(null);
  const activeTypingField = isFullscreen && typingField ? fullscreenField : typingField;
  const physicalCapsLockEnabled = isMacClient && !activeTypingField;
  const typing = useTypeByCharacter({
    field: isOcrMode || watching ? null : activeTypingField,
    macClient: isMacClient,
    layout: keyboardLayout,
    typeText,
    handleKeyPress,
  });
  const lastKeyDownRef = useRef<{ hidKey: number; time: number } | null>(null);
  const altGrLoopRef = useRef(false);

  useEffect(() => {
    // These transitions can hide physical Caps events. Invalidate local
    // observation without synchronizing the lock state of the remote host.
    capsLockObservationInterruptedRef.current = true;
  }, [peerConnection, isOcrMode, physicalCapsLockEnabled, watching]);

  useResizeObserver({
    ref: videoElm as React.RefObject<HTMLElement>,
    onResize: handleResize,
  });

  const updateVideoSizeStore = useCallback(
    (videoElm: HTMLVideoElement) => {
      setVideoClientSize(videoElm.clientWidth, videoElm.clientHeight);
      setVideoSize(videoElm.videoWidth, videoElm.videoHeight);
    },
    [setVideoClientSize, setVideoSize],
  );

  const onVideoPlaying = useCallback(() => {
    setIsPlaying(true);
    if (videoElm.current) updateVideoSizeStore(videoElm.current);
  }, [updateVideoSizeStore]);

  // Restoring EDID for idle display hiding cycles HDMI hotplug on the bridge.
  // The host can report no_signal/no_lock while it re-enumerates the display,
  // so keep the startup UI in the loading state before showing a persistent
  // HDMI error.
  useEffect(() => {
    if (peerConnectionState !== "connected" || isPlaying) {
      setIsInitialHdmiErrorGraceActive(false);
      return;
    }

    setIsInitialHdmiErrorGraceActive(true);
    const timeout = window.setTimeout(() => {
      setIsInitialHdmiErrorGraceActive(false);
    }, initialHdmiErrorGraceMs);

    return () => {
      window.clearTimeout(timeout);
    };
  }, [isPlaying, peerConnectionState]);

  // Safety net: the device resolves every switch, so reaching this timeout
  // means the resolution event never arrived here (lost to session churn or
  // a reload race). Resync from the device instead of trusting stale state,
  // and only report a failure if the device really is still switching.
  useEffect(() => {
    if (!isSourceSwitching) {
      setSourceSwitchTimedOut(false);
      return;
    }
    const timeout = window.setTimeout(() => {
      setSourceSwitchTimedOut(true);
      sendRpc("getVideoState", {}, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          notifications.error(m.video_overlay_source_switch_timeout());
          return;
        }
        const state = resp.result as RpcVideoState;
        applyVideoState(state);
        if (state.source === "switching_to_guest" || state.source === "switching_to_physical") {
          notifications.error(m.video_overlay_source_switch_timeout());
        }
      });
    }, sourceSwitchTimeoutMs);
    return () => window.clearTimeout(timeout);
  }, [isSourceSwitching, videoSource, sendRpc, applyVideoState]);

  // On mount, get the video size
  useEffect(
    function updateVideoSizeOnMount() {
      if (videoElm.current) updateVideoSizeStore(videoElm.current);
    },
    [updateVideoSizeStore],
  );

  // Store video and container element references
  useEffect(
    function storeVideoElementRef() {
      setVideoElement(videoElm.current);
      setContainerElement(fullscreenContainerRef.current);
      return () => {
        setVideoElement(null);
        setContainerElement(null);
      };
    },
    [setVideoElement, setContainerElement],
  );

  // Pointer lock and keyboard lock related
  const isFullscreenEnabled = document.fullscreenEnabled;

  const requestPointerLock = useCallback(async () => {
    if (!isPointerLockPossible || videoElm.current === null || document.pointerLockElement) return;

    try {
      await videoElm.current.requestPointerLock();
    } catch {
      // ignore errors
    }
  }, [isPointerLockPossible]);

  const requestKeyboardLock = useCallback(async () => {
    if (videoElm.current === null) return;

    if (navigator && "keyboard" in navigator) {
      try {
        // @ts-expect-error - keyboard lock is not supported in all browsers
        await navigator.keyboard.lock();
        keyboardLockedRef.current = true;
        setIsKeyboardLockActive(true);
      } catch {
        // ignore errors
      }
    }
  }, [setIsKeyboardLockActive]);

  const releaseKeyboardLock = useCallback(() => {
    if (navigator && "keyboard" in navigator) {
      try {
        // @ts-expect-error - keyboard unlock is not supported in all browsers
        navigator.keyboard.unlock();
      } catch {
        // ignore errors
      }
      keyboardLockedRef.current = false;
      setIsKeyboardLockActive(false);
    }
  }, [setIsKeyboardLockActive]);

  const announcePointerLock = useCallback(() => {
    const locked = document.pointerLockElement !== null;
    if (pointerLockAnnouncedRef.current === locked) return;
    pointerLockAnnouncedRef.current = locked;
    if (!locked) {
      notifications.success(m.video_pointer_lock_disabled());
      return;
    }
    notifications.success(
      keyboardLockedRef.current ? m.video_input_lock_enabled() : m.video_pointer_lock_enabled(),
    );
  }, []);

  useEffect(() => {
    if (!videoElm.current) return;
    if (!isPointerLockPossible && document.pointerLockElement) document.exitPointerLock();

    const handlePointerLockChange = () => {
      const locked = document.pointerLockElement !== null;
      setIsPointerLockActive(locked);
      if (!locked) releaseRelMouseButtons();
      if (!fullscreenPendingRef.current) announcePointerLock();
    };

    const abortController = new AbortController();
    const signal = abortController.signal;

    document.addEventListener("pointerlockchange", handlePointerLockChange, { signal });

    return () => {
      abortController.abort();
    };
  }, [announcePointerLock, isPointerLockPossible, releaseRelMouseButtons]);

  const enterFullscreen = useCallback(
    async (lockPointer: boolean) => {
      if (!isFullscreenEnabled || !fullscreenContainerRef.current) return;
      if (fullscreenPendingRef.current) return;
      fullscreenPendingRef.current = true;
      const pointerWasLocked = document.pointerLockElement !== null;

      // per https://wicg.github.io/keyboard-lock/#system-key-press-handler
      // If keyboard lock is activated after fullscreen is already in effect, then the user my
      // see multiple messages about how to exit fullscreen. For this reason, we recommend that
      // developers call lock() before they enter fullscreen:
      await requestKeyboardLock();
      if (lockPointer) await requestPointerLock();

      try {
        await fullscreenContainerRef.current.requestFullscreen({
          navigationUI: "show",
        });
        if (lockPointer) await requestPointerLock();
      } catch {
        releaseKeyboardLock();
        if (lockPointer && !pointerWasLocked) document.exitPointerLock();
        return;
      } finally {
        fullscreenPendingRef.current = false;
      }

      announcePointerLock();
    },
    [
      announcePointerLock,
      isFullscreenEnabled,
      releaseKeyboardLock,
      requestKeyboardLock,
      requestPointerLock,
    ],
  );

  const requestFullscreen = useCallback(
    () => enterFullscreen(mouseMode === "relative"),
    [enterFullscreen, mouseMode],
  );

  const lockPointerInFullscreen = useCallback(async () => {
    if (!keyboardLockedRef.current) await requestKeyboardLock();
    await requestPointerLock();
  }, [requestKeyboardLock, requestPointerLock]);

  // setup to release the keyboard lock anytime the fullscreen ends
  useEffect(() => {
    if (!videoElm.current) return;

    const handleFullscreenChange = () => {
      setIsFullscreen(document.fullscreenElement !== null);
      if (!document.fullscreenElement) {
        releaseKeyboardLock();
      }
    };

    document.addEventListener("fullscreenchange", handleFullscreenChange);
  }, [releaseKeyboardLock]);

  const absMouseMoveHandler = useMemo(
    () =>
      getAbsMouseMoveHandler({
        videoClientWidth,
        videoClientHeight,
        videoWidth,
        videoHeight,
      }),
    [getAbsMouseMoveHandler, videoClientWidth, videoClientHeight, videoWidth, videoHeight],
  );

  const relMouseMoveHandler = useMemo(() => getRelMouseMoveHandler(), [getRelMouseMoveHandler]);

  // Resizing the video or changing wheel settings must not drop queued
  // pointer lock movement. Read the latest handlers without resubscribing.
  const absoluteMotion = useEffectEvent(absMouseMoveHandler);
  const mouseWheelHandler = useEffectEvent(getMouseWheelHandler());

  // A click or key on the video is a user gesture: use it to start audio when
  // the autoplay policy blocked it, instead of asking for a second click.
  const retryBlockedAudio = useCallback(() => {
    if (!audioAutoplayBlocked) return;
    audioElm.current
      ?.play()
      .then(() => setAudioAutoplayBlocked(false))
      .catch(() => {});
  }, [audioAutoplayBlocked]);

  const clipboardChordCodes = useRef(new Set<string>());
  const returnPasteFocus = useRef<(() => void) | null>(null);
  const handlePhysicalCapsLock = useCallback(
    (e: KeyboardEvent, hidKey: number) => {
      if (!physicalCapsLockEnabled) return false;
      const capsLock = e.getModifierState("CapsLock");
      if (hidKey !== keys.CapsLock) {
        // Rebase from ordinary input after Caps changed outside this document
        // (or in an input overlay). Observation alone never sends a Caps pulse.
        // A changed state also disproves any old pending paired release.
        if (lastCapsLockStateRef.current !== capsLock) lastCapsLockEventTypeRef.current = null;
        lastCapsLockStateRef.current = capsLock;
        capsLockObservationInterruptedRef.current = false;
        return false;
      }

      // macOS Chromium can emit only down on enable and only up on disable.
      // Observe the lock state to also deduplicate browsers that emit a normal
      // down/up pair. A first event counts even when Caps was already enabled
      // locally; this is one toggle, NOT synchronization with the remote LED.
      // Requires accurate getModifierState("CapsLock") on Caps events.
      if (!e.repeat) {
        const stateChanged = lastCapsLockStateRef.current !== capsLock;
        const trailingRelease =
          e.type === "keyup" && lastCapsLockEventTypeRef.current === "keydown" && !stateChanged;
        // After a known observation gap, equal state can mean a new press
        // following an unseen toggle elsewhere. Still swallow the trailing
        // release of a paired keydown that was already handled before blur.
        const resumedPress = capsLockObservationInterruptedRef.current && !trailingRelease;
        lastCapsLockStateRef.current = capsLock;
        lastCapsLockEventTypeRef.current = e.type;
        capsLockObservationInterruptedRef.current = false;
        if (stateChanged || resumedPress) {
          // handleKeyPress queues synchronously on the existing ordered path.
          // No await/timer: release stays in this session and preserves other
          // held keys, unlike a full keyboard reset or a macro.
          void handleKeyPress(hidKey, true);
          void handleKeyPress(hidKey, false);
        }
      }
      return true;
    },
    [handleKeyPress, physicalCapsLockEnabled],
  );

  const keyDownHandler = useCallback(
    (e: KeyboardEvent) => {
      if (isOcrMode) return; // Let OCR overlay handle keys
      retryBlockedAudio();
      if (!e.repeat) {
        if (takesClipboardChord(e, guestClipboard)) clipboardChordCodes.current.add(e.code);
        else clipboardChordCodes.current.delete(e.code);
      }
      const agent = useAgentStore.getState();
      if (agentWatching(agent)) {
        e.preventDefault();
        if (!e.repeat) agent.noteBlockedInput();
        return;
      }
      if (clipboardChordCodes.current.has(e.code)) {
        // Ctrl+Shift+V keeps its default action so the browser fires `paste`;
        // Ctrl+Shift+C is handled here. Neither chord reaches the target, and
        // a held chord transfers once: cancelling the repeat also cancels the
        // `paste` event it would fire.
        if (e.repeat || e.code === "KeyC") e.preventDefault();
        if (!e.repeat && e.code === "KeyC") void copyFromGuest();
        if (!e.repeat && e.code === "KeyV") {
          returnPasteFocus.current?.();
          returnPasteFocus.current = lendFocus(
            document.fullscreenElement ? fullscreenField : pasteField,
          );
        }
        return;
      }
      const code = eventKeyCode(e);
      const hidKey = typing.hidKey(e, code, true);
      if (typing.keyDown(e)) return;
      e.preventDefault();

      if (hidKey === undefined) {
        console.warn(`Key down not mapped: ${code}`);
        return;
      }

      if (handlePhysicalCapsLock(e, hidKey)) return;

      // Detect Windows synthetic AltGr (CtrlLeft then AltRight within ~3ms) and cancel the synthetic Ctrl
      if (isWindowsClient) {
        // Buffer ControlLeft briefly; if no AltRight follows within the threshold, treat it as a real ControlLeft press.
        if (hidKey === keys.ControlLeft) {
          const controlLeftDownTime = e.timeStamp;
          lastKeyDownRef.current = { hidKey, time: controlLeftDownTime };
          setTimeout(() => {
            if (
              lastKeyDownRef.current?.hidKey === keys.ControlLeft &&
              lastKeyDownRef.current.time === controlLeftDownTime
            ) {
              lastKeyDownRef.current = null;
              if (!agentWatching(useAgentStore.getState())) handleKeyPress(keys.ControlLeft, true);
            }
          }, altGrSyntheticThresholdMs);
          return;
        }

        // If AltRight arrives shortly after ControlLeft, treat the pair as AltGr and cancel the pending ControlLeft.
        if (
          hidKey === keys.AltRight &&
          lastKeyDownRef.current?.hidKey === keys.ControlLeft &&
          e.timeStamp - lastKeyDownRef.current.time <= altGrSyntheticThresholdMs
        ) {
          altGrLoopRef.current = true;
          lastKeyDownRef.current = null;
        }

        // Microsoft IME fix:
        // Effective keydown events are consumed by IME (reported as "Process"),
        // so we handle the full press/release cycle in the keyup handler instead.
        if (["Zenkaku", "Hankaku", "ZenkakuHankaku"].includes(e.key)) {
          return;
        }
      }

      if (typing.beforePress(hidKey)) return;

      // When pressing the meta key + another key, the key will never trigger a keyup
      // event, so we need to clear the keys after a short delay
      // https://bugs.chromium.org/p/chromium/issues/detail?id=28089
      // https://bugzilla.mozilla.org/show_bug.cgi?id=1299553
      if (e.metaKey && hidKey < 0xe0) {
        setTimeout(() => {
          console.debug(`Forcing the meta key release of associated key: ${hidKey}`);
          handleKeyPress(hidKey, false);
        }, 10);
      }
      console.debug(`Key down: ${hidKey}`);
      handleKeyPress(hidKey, true);

      if (!isKeyboardLockActive && !isMacClient && hidKey === keys.MetaLeft) {
        // outside macOS a system menu can take the focus and swallow this keyup
        setTimeout(() => {
          console.debug(`Forcing the left meta key release`);
          handleKeyPress(hidKey, false);
        }, 100);
      }
    },
    [
      handleKeyPress,
      handlePhysicalCapsLock,
      isKeyboardLockActive,
      isMacClient,
      isOcrMode,
      isWindowsClient,
      retryBlockedAudio,
      guestClipboard,
      copyFromGuest,
      fullscreenField,
      pasteField,
      typing,
    ],
  );

  const keyUpHandler = useCallback(
    async (e: KeyboardEvent) => {
      if (isOcrMode) return; // Let OCR overlay handle keys
      // The clipboard chords never reached the target on keydown.
      if (clipboardChordCodes.current.delete(e.code)) {
        if (e.code === "KeyV") {
          returnPasteFocus.current?.();
          returnPasteFocus.current = null;
        }
        return;
      }
      e.preventDefault();
      const agent = useAgentStore.getState();
      if (agentWatching(agent)) {
        lastKeyDownRef.current = null;
        return;
      }
      const code = eventKeyCode(e);
      const hidKey = typing.hidKey(e, code, false);
      if (typing.keyUp(e, hidKey)) return;

      if (hidKey === undefined) {
        console.warn(`Key up not mapped: ${code}`);
        return;
      }

      if (handlePhysicalCapsLock(e, hidKey)) return;

      if (isWindowsClient) {
        // On Windows, handle ControlLeft specially to preserve FIFO semantics with AltGr buffering.
        if (hidKey === keys.ControlLeft) {
          // Synthetic AltGr ControlLeft: never sent a down, swallow the release as well.
          if (altGrLoopRef.current) {
            altGrLoopRef.current = false;
            return;
          }

          // Very fast real Ctrl tap: flush the pending down before the up.
          if (lastKeyDownRef.current?.hidKey === keys.ControlLeft) {
            handleKeyPress(keys.ControlLeft, true);
          }

          lastKeyDownRef.current = null;
        }

        // Microsoft IME fix:
        // Synthesize the missing keydown event to ensure a complete key press cycle.
        if (["Zenkaku", "Hankaku", "ZenkakuHankaku"].includes(e.key)) {
          console.debug(`Synthesizing missed key down for IME key: ${e.key}`);
          handleKeyPress(hidKey, true);
        }
      }

      if (isMacClient && hidKey === keys.MetaLeft) return; // released by releaseLeftMeta

      console.debug(`Key up: ${hidKey}`);
      handleKeyPress(hidKey, false);
    },
    [handleKeyPress, handlePhysicalCapsLock, isMacClient, isOcrMode, isWindowsClient, typing],
  );

  const videoKeyUpHandler = useCallback((e: KeyboardEvent) => {
    if (!videoElm.current) return;

    // In fullscreen mode in chrome & safari, the space key is used to pause/play the video
    // there is no way to prevent this, so we need to simply force play the video when it's paused.
    // Fix only works in chrome based browsers.
    if (e.code === "Space") {
      if (videoElm.current.paused) {
        console.debug("Force playing video");
        videoElm.current.play();
      }
    }
  }, []);

  const videoKeyDownHandler = useCallback((e: KeyboardEvent) => {
    // Prevent the browser's native <video> play/pause toggle on Space.
    // The document-level keyDownHandler already calls preventDefault, but
    // in fullscreen the video element receives the event first.
    if (e.code === "Space") {
      e.preventDefault();
    }
  }, []);

  const addStreamToVideoElm = useCallback(
    (mediaStream: MediaStream) => {
      if (!videoElm.current) return;
      const videoElmRefValue = videoElm.current;
      videoElmRefValue.srcObject = mediaStream;
      updateVideoSizeStore(videoElmRefValue);
    },
    [updateVideoSizeStore],
  );

  usePictureSchedule(
    useCallback(() => {
      const stream = videoElm.current?.srcObject;
      if (stream instanceof MediaStream) addStreamToVideoElm(stream);
    }, [addStreamToVideoElm]),
  );

  useEffect(
    function updateVideoStream() {
      // Each new peer connection brings a new MediaStream, so this is where isPlaying resets.
      // An ICE disconnect that recovers keeps the stream, and the video element keeps playing.
      setIsPlaying(false);

      if (!mediaStream) {
        if (videoElm.current) videoElm.current.srcObject = null;
        return;
      }

      addStreamToVideoElm(mediaStream);
    },
    [addStreamToVideoElm, mediaStream],
  );

  // Fetch the device's audio-enabled state once the RPC channel is ready.
  // We only attach the <audio> element below when it's true — otherwise
  // Firefox prompts for audio autoplay permission on a silent stream that
  // would never actually play any sound.
  useEffect(
    function fetchAudioConfig() {
      if (peerConnection?.connectionState !== "connected") return;
      sendRpc("getAudioConfig", {}, (resp: JsonRpcResponse) => {
        if ("error" in resp) return;
        const { enabled } = resp.result as { enabled: boolean };
        useHostMediaStore.getState().setSpeakerSound(enabled);
      });
    },
    [peerConnection?.connectionState, sendRpc],
  );

  useEffect(
    function forgetSpeakerSoundWithSession() {
      return () => useHostMediaStore.getState().setSpeakerSound(null);
    },
    [peerConnection],
  );

  // Audio plays through a separate <audio> element because the <video> is
  // muted (kept muted so video autoplay isn't blocked when no user gesture
  // has been recorded). If the browser blocks audio autoplay, a small banner
  // surfaces a click target while video playback and input continue.
  useEffect(
    function updateAudioStream() {
      const elm = audioElm.current;
      if (!elm || !mediaStream || !audioEnabled) return;

      elm.srcObject = mediaStream;
      elm
        .play()
        .then(() => setAudioAutoplayBlocked(false))
        // Only the autoplay policy needs a click; a play() interrupted by the
        // next stream change is not a permission problem.
        .catch((error: unknown) =>
          setAudioAutoplayBlocked((error as DOMException | undefined)?.name === "NotAllowedError"),
        );

      return () => {
        elm.srcObject = null;
        setAudioAutoplayBlocked(false);
      };
    },
    [mediaStream, mediaStreamTrackVersion, audioEnabled],
  );

  // A paste event only reaches the document when Ctrl+Shift+V was left to
  // its default action above (plain Ctrl+V is cancelled and forwarded), or
  // when the browser's Edit menu was used. Either way it is a deliberate
  // request to paste this browser's clipboard into the target.
  const pasteHandler = useCallback(
    (e: ClipboardEvent) => {
      const typingTarget =
        e.target === typingField || e.target === fullscreenField || e.target === pasteField;
      if (isOcrMode || (isEditableTarget(e.target) && !typingTarget)) return;
      e.preventDefault();
      returnPasteFocus.current?.();
      returnPasteFocus.current = null;
      if (agentWatching(useAgentStore.getState())) return;
      const text = e.clipboardData?.getData("text/plain") ?? "";
      if (!text) {
        notifications.error(m.clipboard_paste_empty());
        return;
      }
      void pasteViaGuest(text).then(async result => {
        if (result !== "unavailable") return;
        // Without an OS Services clipboard the paste popover types the text,
        // showing which characters the keyboard layout cannot produce.
        if (document.fullscreenElement) await document.exitFullscreen().catch(() => undefined);
        setPendingPasteText(text);
      });
    },
    [fullscreenField, isOcrMode, pasteField, pasteViaGuest, setPendingPasteText, typingField],
  );

  // Setup Keyboard Events
  useEffect(
    function setupKeyboardEvents() {
      const abortController = new AbortController();
      const signal = abortController.signal;

      document.addEventListener("keydown", keyDownHandler, { signal });
      document.addEventListener("keyup", keyUpHandler, { signal });

      // the paste panel and other local UI stop the keyup before it bubbles up to the document.
      // macOS can swallow it for a system shortcut such as Cmd+Shift+4, without a window blur,
      // so a later event without Command releases the key too.
      const releaseLeftMeta = (e: KeyboardEvent | PointerEvent) => {
        const isKeyUp = e.type === "keyup" && "code" in e && e.code === "MetaLeft";
        if (isKeyUp || !e.metaKey) releaseHeldKey(keys.MetaLeft);
      };
      if (isMacClient) {
        for (const type of ["keydown", "keyup", "pointerdown", "pointermove"] as const) {
          document.addEventListener(type, releaseLeftMeta, { capture: true, signal });
        }
      }

      // Form fields/popovers can stop propagation without blurring the window.
      // A focus change invalidates observation but sends no remote input.
      document.addEventListener(
        "focusin",
        () => {
          capsLockObservationInterruptedRef.current = true;
        },
        { signal },
      );

      if (osServices || typingField) document.addEventListener("paste", pasteHandler, { signal });

      const resetKeyboard = () => {
        capsLockObservationInterruptedRef.current = true;
        returnPasteFocus.current?.();
        returnPasteFocus.current = null;
        if (!agentWatching(useAgentStore.getState())) void resetKeyboardState();
      };
      window.addEventListener("blur", resetKeyboard, { signal });
      document.addEventListener("visibilitychange", resetKeyboard, { signal });

      return () => {
        abortController.abort();
      };
    },
    [
      isMacClient,
      keyDownHandler,
      keyUpHandler,
      osServices,
      pasteHandler,
      releaseHeldKey,
      resetKeyboardState,
      typingField,
    ],
  );

  // Setup Video Event Listeners
  useEffect(
    function setupVideoEventListeners() {
      const videoElmRefValue = videoElm.current;
      if (!videoElmRefValue) return;

      const abortController = new AbortController();
      const signal = abortController.signal;

      // To prevent the video from being paused when the user presses a space in fullscreen mode
      videoElmRefValue.addEventListener("keydown", videoKeyDownHandler, { signal });
      videoElmRefValue.addEventListener("keyup", videoKeyUpHandler, { signal });
      videoElmRefValue.addEventListener("mousedown", retryBlockedAudio, { signal });

      // We need to know when the video is playing to update state and video size
      videoElmRefValue.addEventListener("playing", onVideoPlaying, { signal });
      // A stream resolution change only fires resize, so the store size would go stale
      videoElmRefValue.addEventListener("resize", () => updateVideoSizeStore(videoElmRefValue), {
        signal,
      });

      return () => {
        abortController.abort();
      };
    },
    [
      onVideoPlaying,
      videoKeyDownHandler,
      videoKeyUpHandler,
      retryBlockedAudio,
      updateVideoSizeStore,
    ],
  );

  const cancelPendingPosition = useRef<(() => void) | undefined>(undefined);

  // Pixel offsets from the old video size no longer map to the same point.
  // Pointer lock deltas are independent of the video size.
  useLayoutEffect(() => {
    cancelPendingPosition.current?.();
  }, [absMouseMoveHandler]);

  // Discard queued movement when the channel, video source, mode or
  // input authority changes, before a timer can use the new handlers.
  useLayoutEffect(
    function setMouseModeEventListeners() {
      const videoElmRefValue = videoElm.current;
      if (!videoElmRefValue) return;

      const isRelativeMouseMode = mouseMode === "relative";
      const mouseHandler = (
        e: MouseEvent,
        sample: MouseMotion = e,
        locked = !!document.pointerLockElement,
      ) => {
        const agent = useAgentStore.getState();
        if (agentWatching(agent) && !dragInProgressRef.current) {
          if (e.type === "pointerdown") agent.noteBlockedInput();
          return;
        }
        if (!isRelativeMouseMode && "pointerType" in e && e.pointerType === "touch") return;
        dragInProgressRef.current = e.buttons !== 0;
        if (isRelativeMouseMode || locked) relMouseMoveHandler(sample);
        else absoluteMotion(sample);
      };

      const wheelHandler = (e: WheelEvent) => {
        const agent = useAgentStore.getState();
        if (agentWatching(agent)) return;
        mouseWheelHandler(e);
      };

      const abortController = new AbortController();
      const signal = abortController.signal;

      cancelPendingPosition.current = listenForMouseMotion(videoElmRefValue, mouseHandler, {
        signal,
        mode: mouseMode,
        localControl: isOnDevice && !watching,
      });
      videoElmRefValue.addEventListener("pointerdown", mouseHandler, { signal });
      videoElmRefValue.addEventListener("pointerup", mouseHandler, { signal });
      videoElmRefValue.addEventListener("wheel", wheelHandler, {
        signal,
        passive: true,
      });

      if (isRelativeMouseMode) {
        containerRef.current?.addEventListener(
          "click",
          (e: MouseEvent) => {
            const target = e.target as Element;
            if (target !== videoElmRefValue) {
              const overlays = [diagnosisRef.current, overlaysRef.current].find(area =>
                area?.contains(target),
              );
              if (!hdmiError || !overlays) return;

              const isOnControl = Array.from(overlays.querySelectorAll("a, button")).some(el => {
                const r = el.getBoundingClientRect();
                return (
                  e.clientX >= r.left &&
                  e.clientX <= r.right &&
                  e.clientY >= r.top &&
                  e.clientY <= r.bottom
                );
              });
              if (isOnControl) return;
            }

            if (agentWatching(useAgentStore.getState())) return;
            void requestPointerLock();
          },
          { signal },
        );
      } else {
        // Reset the mouse position when the window is blurred or the document is hidden
        const resetMouse = () => {
          if (!agentWatching(useAgentStore.getState())) resetMousePosition();
        };
        window.addEventListener("blur", resetMouse, { signal });
        document.addEventListener("visibilitychange", resetMouse, { signal });
      }

      const preventContextMenu = (e: MouseEvent) => e.preventDefault();
      videoElmRefValue.addEventListener("contextmenu", preventContextMenu, { signal });

      // Suppress browser Back/Forward navigation on X1/X2 mouse buttons so
      // those presses are forwarded to the remote target instead.
      const preventXButtonNav = (e: MouseEvent) => {
        if (e.button === 3 || e.button === 4) e.preventDefault();
      };
      videoElmRefValue.addEventListener("mousedown", preventXButtonNav, { signal });
      videoElmRefValue.addEventListener("mouseup", preventXButtonNav, { signal });
      videoElmRefValue.addEventListener("auxclick", preventXButtonNav, { signal });

      return () => {
        cancelPendingPosition.current = undefined;
        abortController.abort();
      };
    },
    [
      hdmiError,
      requestPointerLock,
      relMouseMoveHandler,
      resetMousePosition,
      mouseMode,
      videoSource,
      watching,
    ],
  );

  useEffect(
    function enterOcrMode() {
      if (isOcrMode) releaseHeldKeys();
    },
    [isOcrMode, releaseHeldKeys],
  );

  useEffect(
    function enterWatchMode() {
      if (!watching) return;
      releaseHeldKeys();
      if (document.pointerLockElement) document.exitPointerLock();
    },
    [watching, releaseHeldKeys],
  );

  const containerRef = useRef<HTMLDivElement>(null);

  const diagnosisCard = (
    <DiagnosisCard
      diagnosis={shownDiagnosis.current}
      onAction={action => handleDiagnosisAction(action)}
      busy={
        sweepTitle
          ? { action: "edidSweep", text: sweepTitle }
          : restoringEdid
            ? { action: "restoreEdid", text: "" }
            : undefined
      }
    />
  );

  function handleDiagnosisAction(action: CardAction) {
    if (action in settingsPages) {
      setDisableVideoFocusTrap(true);
      navigateTo(settingsPages[action as keyof typeof settingsPages]);
      return;
    }
    if (action === "edidSweep") {
      void startEdidSweep();
      return;
    }
    if (action === "reconnect") {
      onRetryConnection();
      return;
    }
    if (action === "wake") {
      sendRpc("wakeHost", {}, (resp: JsonRpcResponse) => {
        if ("error" in resp) console.error("Failed to wake host", resp.error);
      });
      return;
    }
    if (action === "restoreEdid") {
      const attempt = ++restoreAttempt.current;
      setRestoringEdid(true);
      const timeout = setTimeout(() => {
        if (restoreAttempt.current !== attempt) return;
        restoreAttempt.current++;
        setRestoringEdid(false);
      }, RESTORE_TIMEOUT_MS);
      sendRpc("setEDID", { edid: "" }, (resp: JsonRpcResponse) => {
        if (restoreAttempt.current !== attempt) return;
        clearTimeout(timeout);
        setRestoringEdid(false);
        if ("error" in resp) {
          notifications.error(m.diagnosis_edid_restore_failed());
          return;
        }
        notifications.success(m.diagnosis_edid_restored());
        edidChanged();
      });
      return;
    }
    videoElm.current?.play().then(
      () => setPlayError(null),
      () => undefined,
    );
    audioElm.current
      ?.play()
      .then(() => setAudioAutoplayBlocked(false))
      .catch(() => undefined);
  }

  const videoHidden =
    showDiagnosis || isVideoLoading || hdmiError || !!screen || peerConnectionState !== "connected";
  const videoShown = !videoHidden && !heldByKvm;
  const setVideoShown = useAgentStore(state => state.setVideoShown);
  useEffect(() => {
    setVideoShown(videoShown);
    return () => setVideoShown(false);
  }, [videoShown, setVideoShown]);

  const offersPointerLock =
    isPointerLockPossible &&
    isFullscreen &&
    !isPointerLockActive &&
    videoShown &&
    videoWidth > 0 &&
    videoHeight > 0 &&
    !watching;
  const [pointerLockOfferEnded, setPointerLockOfferEnded] = useState(false);
  useEffect(() => {
    if (!offersPointerLock) return;
    const timeout = window.setTimeout(() => setPointerLockOfferEnded(true), pointerLockOfferMs);
    return () => {
      window.clearTimeout(timeout);
      setPointerLockOfferEnded(false);
    };
  }, [offersPointerLock]);
  const showInputLockDialog = offersPointerLock && !settings.inputLockExplained;
  const showPointerLockBanner =
    offersPointerLock && settings.inputLockExplained && !pointerLockOfferEnded;

  // Conditionally set the filter style so we don't fallback to software rendering if these values are default of 1.0
  const videoStyle = useMemo(() => {
    const style: React.CSSProperties = {};
    if (videoSaturation !== 1.0 || videoBrightness !== 1.0 || videoContrast !== 1.0) {
      style.filter = `saturate(${videoSaturation}) brightness(${videoBrightness}) contrast(${videoContrast})`;
    }
    if (videoScaling === "actual" && videoWidth && videoHeight) {
      style.width = videoWidth / devicePixelRatio;
      style.height = videoHeight / devicePixelRatio;
      style.maxHeight = "100%";
    }
    return style;
  }, [
    videoSaturation,
    videoBrightness,
    videoContrast,
    videoScaling,
    videoWidth,
    videoHeight,
    devicePixelRatio,
  ]);

  return (
    <div className="grid h-full w-full grid-rows-(--grid-layout)">
      <div
        className={cx("flex min-h-[39.5px] min-w-0 flex-col", {
          "[@media(max-height:500px)_and_(pointer:coarse)]:hidden": isVirtualKeyboardEnabled,
        })}
      >
        <div className="flex flex-col">
          <Actionbar
            requestFullscreen={requestFullscreen}
            disabled={peerConnection?.connectionState !== "connected"}
            lead={barLead}
            trail={barTrail}
          />
          <fieldset disabled={peerConnection?.connectionState !== "connected"} className="contents">
            <MacroBar />
          </fieldset>
        </div>
      </div>

      <div ref={containerRef} className="row-start-2 h-full overflow-hidden">
        <div className="relative h-full bg-column">
          <div className="flex h-full flex-col">
            <div className="relative grow overflow-hidden">
              <div className="flex h-full flex-col">
                <div className="grid grow grid-cols-[minmax(0,1fr)] grid-rows-(--grid-bodyFooter) overflow-hidden">
                  <div className="relative mx-4 my-2 flex items-center justify-center overflow-hidden">
                    <div
                      ref={fullscreenContainerRef}
                      className="relative flex h-full w-full items-center justify-center"
                    >
                      <video
                        ref={videoElm}
                        autoPlay
                        controls={false}
                        onPlaying={onVideoPlaying}
                        onPlay={onVideoPlaying}
                        onPause={e => void e.currentTarget.play().catch(() => {})}
                        muted
                        playsInline
                        disablePictureInPicture
                        controlsList="nofullscreen"
                        style={videoStyle}
                        className={cx(
                          "h-full w-full touch-none object-contain transition-[opacity,scale] duration-500 ease-[cubic-bezier(0.23,1,0.32,1)]",
                          {
                            "cursor-none": settings.isCursorHidden && !watching,
                            "pointer-events-none": isOcrMode,
                            "scale-[0.985] opacity-0!": videoHidden,
                          },
                        )}
                      />
                      {audioEnabled && <audio ref={audioElm} autoPlay playsInline hidden />}
                      {pasteField && <TypingField ref={setFullscreenField} />}
                      {typingField && (
                        <div
                          role="status"
                          aria-live="polite"
                          className="pointer-events-none absolute bottom-3 left-1/2 z-10 -translate-x-1/2"
                        >
                          {typing.skipped && (
                            <div
                              data-testid="type-by-character-skipped"
                              className="flex items-center gap-1.5 rounded-lg bg-amber-500 px-3 py-1.5 text-sm whitespace-nowrap text-white shadow-md"
                            >
                              <KeyboardOffIcon className="size-4 shrink-0" aria-hidden />
                              <span>{typing.skipped}</span>
                              <span className="opacity-80">· {keyboardLayout?.name}</span>
                            </div>
                          )}
                        </div>
                      )}
                      <OcrOverlay />
                      <AgentVideoOverlay />
                      <VideoTouch
                        video={videoElm}
                        enabled={mouseMode === "absolute" && !isOcrMode && !watching}
                        send={sample => {
                          cancelPendingPosition.current?.();
                          absMouseMoveHandler(sample);
                        }}
                        scroll={scrollBy}
                      />
                      {peerConnection?.connectionState == "connected" && !screen && (
                        <div className="pointer-events-none absolute inset-0 flex animate-appear items-center justify-center">
                          <div ref={overlaysRef} className="relative h-full w-full rounded-md">
                            <LoadingConnectionOverlay
                              show={showSourceSwitchOverlay}
                              text={
                                videoSource === "switching_to_physical"
                                  ? m.video_overlay_switching_to_physical()
                                  : m.video_overlay_switching_to_guest()
                              }
                            />
                            <VideoPausedOverlay
                              show={updatePausesVideo}
                              title={m.video_overlay_update_paused_title()}
                              description={m.video_overlay_update_paused_description()}
                            />
                            <VideoPausedOverlay
                              show={downloadPausesVideo && !updatePausesVideo}
                              title={m.video_overlay_download_paused_title()}
                              description={m.video_overlay_download_paused_description()}
                            />
                            <VideoBanners>
                              <AudioPermissionBanner
                                show={
                                  isPlaying && audioEnabled && audioAutoplayBlocked && !hdmiError
                                }
                                onEnableAudio={() => {
                                  audioElm.current
                                    ?.play()
                                    .then(() => setAudioAutoplayBlocked(false))
                                    .catch(() => undefined);
                                }}
                              />
                              <PointerLockBanner
                                show={showPointerLockBanner}
                                keyboard={isKeyboardLockActive}
                                onLock={lockPointerInFullscreen}
                              />
                            </VideoBanners>
                          </div>
                        </div>
                      )}
                      <AnimatePresence>
                        {showDiagnosis && (
                          <motion.div
                            ref={diagnosisRef}
                            className="absolute inset-0"
                            initial={{ opacity: 0 }}
                            animate={{ opacity: 1 }}
                            exit={{ opacity: 0, scale: 0.985 }}
                            transition={{ duration: 0.25, ease: [0.23, 1, 0.32, 1] }}
                          >
                            {diagnosisCard}
                          </motion.div>
                        )}
                      </AnimatePresence>
                      {screen && <div className="absolute inset-0 animate-appear">{screen}</div>}
                      <InputLockDialog
                        show={showInputLockDialog}
                        keyboard={isKeyboardLockActive}
                        onLock={() => {
                          settings.setInputLockExplained(true);
                          void lockPointerInFullscreen();
                        }}
                        onClose={() => {
                          setPointerLockOfferEnded(true);
                          settings.setInputLockExplained(true);
                        }}
                      />
                    </div>
                  </div>
                  <VirtualKeyboard />
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
      {!settings.hideStatusBar && !isFullscreen && !(isPhone && isVirtualKeyboardEnabled) && (
        <div className="row-start-3">
          <InfoBar deviceName={deviceName} />
        </div>
      )}
    </div>
  );
}
