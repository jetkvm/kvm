import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { useResizeObserver } from "usehooks-ts";
import { AnimatePresence, motion } from "framer-motion";

import { cx } from "@/cva.config";
import { isWindows } from "@/utils";
import useGuestClipboard from "@hooks/useGuestClipboard";
import useGuestFileDrop from "@hooks/useGuestFileDrop";
import useKeyboard from "@hooks/useKeyboard";
import useKeyboardLayout from "@hooks/useKeyboardLayout";
import useMouse from "@hooks/useMouse";
import usePaste from "@hooks/usePaste";
import { useDevicePixelRatio } from "@hooks/useDevicePixelRatio";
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
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { useHostMediaStore } from "@hooks/useHostMedia";
import VirtualKeyboard from "@components/VirtualKeyboard";
import VideoTouch from "@components/VideoTouch";
import usePhoneLayout from "@hooks/usePhoneLayout";
import Actionbar from "@components/ActionBar";
import MacroBar from "@components/MacroBar";
import InfoBar from "@components/InfoBar";
import {
  AudioPermissionBanner,
  LoadingConnectionOverlay,
  PointerLockBanner,
  VideoBanners,
  VideoPausedOverlay,
} from "@components/VideoOverlay";
import DiagnosisCard from "@components/DiagnosisCard";
import type { CardAction, Diagnosis } from "@/diagnosis/diagnose";
import { useDiagnosisStore } from "@/diagnosis/store";
import { useEdidSweep } from "@/diagnosis/useEdidSweep";
import { useDeviceUiNavigation } from "@hooks/useAppNavigation";
import OcrOverlay from "@components/OcrOverlay";
import AgentVideoOverlay from "@components/AgentVideoOverlay";
import TargetTextInput, { targetTextInputId } from "@components/TargetTextInput";
import { keys } from "@/keyboardMappings";
import { missingChars } from "@/keyboardLayouts";
import {
  clipboardChord,
  collectText,
  isTypedCharacter,
  type ClipboardChord,
} from "@/keyboardPaste";
import notifications from "@/notifications";
import { m } from "@localizations/messages.js";

const initialHdmiErrorGraceMs = 2500;
// The device owns the switch between HDMI capture and OS Services video
// and reports a switching source until the new path has a stable signal
// (or its own give-up). Its worst case is ~38 s (parking wait + teardown +
// 30 s give-up); this longer timeout is only a safety net for a resolution
// event that never reached this client.
const sourceSwitchTimeoutMs = 45_000;

function isEditableTarget(target: EventTarget | null) {
  const element = target as HTMLElement | null;
  return (
    !!element &&
    (element.isContentEditable || element.tagName === "INPUT" || element.tagName === "TEXTAREA")
  );
}

const RESTORE_TIMEOUT_MS = 15_000;

const settingsPages = {
  update: "/settings/general/update",
  restart: "/settings/general/reboot",
  videoSettings: "/settings/video",
};

export default function WebRTCVideo({
  hasConnectionIssues,
  hideStatusBar,
  onRetryConnection,
}: {
  hasConnectionIssues: boolean;
  hideStatusBar?: boolean;
  onRetryConnection: () => void;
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
    window.isSecureContext &&
    "requestPointerLock" in Element.prototype &&
    window.matchMedia("(any-pointer: fine)").matches;

  // Store hooks
  const settings = useSettingsStore();
  const mouseMode = useMouseMode();
  const { handleKeyPress, resetKeyboardState, releaseHeldKeys } = useKeyboard();
  const { pasteText } = usePaste();
  const keyboardLayout = useKeyboardLayout();
  const watching = useAgentStore(agentWatching);
  const dragInProgressRef = useRef(false);
  const {
    getRelMouseMoveHandler,
    getAbsMouseMoveHandler,
    getMouseWheelHandler,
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
  const { osServices, pasteViaGuest, copyFromGuest } = useGuestClipboard();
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
    diagnosis.status !== "ok" && (diagnosis.question <= 5 ? !hasConnectionIssues : !heldByKvm);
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
  const lastKeyDownRef = useRef<{ hidKey: number; time: number } | null>(null);
  const altGrLoopRef = useRef(false);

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

  const mouseWheelHandler = useMemo(() => getMouseWheelHandler(), [getMouseWheelHandler]);

  function getAdjustedKeyCode(e: KeyboardEvent) {
    const key = e.key;
    let code = e.code;

    if (code == "IntlBackslash" && ["`", "~"].includes(key)) {
      code = "Backquote";
    } else if (code == "Backquote" && ["§", "±"].includes(key)) {
      code = "IntlBackslash";
    }
    // For Japanese 106/109
    else if (code === "IntlYen") {
      code = "Yen";
    } else if (code === "IntlRo") {
      code = "KeyRO";
    } else if (code === "Convert") {
      code = "Henkan";
    } else if (code === "NonConvert") {
      code = "Muhenkan";
    } else if (key === "Shift" && code === "") {
      // Microsoft IME fix
      code = "ShiftRight";
    }

    return code;
  }

  // A click or key on the video is a user gesture: use it to start audio when
  // the autoplay policy blocked it, instead of asking for a second click.
  const retryBlockedAudio = useCallback(() => {
    if (!audioAutoplayBlocked) return;
    audioElm.current
      ?.play()
      .then(() => setAudioAutoplayBlocked(false))
      .catch(() => {});
  }, [audioAutoplayBlocked]);

  // Text for a target without an OS Services clipboard is typed by the device,
  // after any paste still being typed. Characters the keyboard layout cannot
  // produce are skipped, and the skipped ones are named.
  const typeIntoTarget = useCallback(
    (text: string) => {
      const skipped = keyboardLayout ? missingChars(keyboardLayout, text) : [];
      if (skipped.length > 0) {
        notifications.error(m.paste_skipped_chars({ chars: skipped.join(" ") }));
      }
      void pasteText(text).catch((error: unknown) =>
        notifications.error(m.paste_modal_failed_paste({ error: String(error) })),
      );
    },
    [keyboardLayout, pasteText],
  );

  // Text inserted into the hidden text input and characters typed without a
  // key code arrive in pieces; collected briefly, each batch is typed as one.
  const collectTypedText = useMemo(() => collectText(typeIntoTarget), [typeIntoTarget]);

  // Text a dictation tool or an IME put into the hidden text input. In OCR
  // mode the keys land in that field and are not for the target, and while an
  // agent is watching the target takes no input.
  const takeInsertedText = useCallback(
    (text: string) => {
      if (isOcrMode) return;
      const agent = useAgentStore.getState();
      if (agentWatching(agent)) {
        agent.noteBlockedInput();
        return;
      }
      collectTypedText(text);
    },
    [isOcrMode, collectTypedText],
  );

  const focusTextInput = useCallback(() => {
    document.getElementById(targetTextInputId)?.focus({ preventScroll: true });
  }, []);

  // The hidden text input takes the focus once the video plays, unless
  // another control has it. On a phone the phone keyboard has its own field.
  useEffect(() => {
    if (!isPlaying || isPhone) return;
    const active = document.activeElement;
    if (!active || active === document.body || active === videoElm.current) focusTextInput();
  }, [isPlaying, isPhone, focusTextInput]);

  // The paste chord whose `paste` event is still to come; see pasteHandler.
  const pendingPasteChord = useRef<ClipboardChord | null>(null);

  const keyDownHandler = useCallback(
    (e: KeyboardEvent) => {
      if (isOcrMode) return; // Let OCR overlay handle keys
      retryBlockedAudio();
      const agent = useAgentStore.getState();
      if (agentWatching(agent)) {
        e.preventDefault();
        if (!e.repeat) agent.noteBlockedInput();
        return;
      }
      const chord = clipboardChord(e, {
        osServices,
        pasteOnCtrlV: settings.pasteOnCtrlV,
        pasteOnCtrlShiftV: settings.pasteOnCtrlShiftV,
      });
      if (chord === "copy") {
        // Ctrl+Shift+C copies from the target and never reaches it; a held
        // chord copies once.
        e.preventDefault();
        if (!e.repeat) void copyFromGuest();
        return;
      }
      if (chord === "injected") {
        // A dictation tool's Ctrl+V keeps its default action: the browser
        // pastes into the hidden text input, which types the text.
        pendingPasteChord.current = null;
        return;
      }
      if (chord) {
        // A paste chord keeps its default action so the browser fires `paste`
        // (preventDefault would stop it), and the V never reaches the target;
        // pasteHandler does the rest. A held chord pastes once: cancelling the
        // repeat also cancels the `paste` event it would fire.
        if (e.repeat) e.preventDefault();
        else pendingPasteChord.current = chord;
        return;
      }
      e.preventDefault();
      const code = getAdjustedKeyCode(e);
      const hidKey = keys[code];

      if (hidKey === undefined) {
        if (isTypedCharacter(e)) {
          collectTypedText(e.key === "Enter" ? "\n" : e.key);
          return;
        }
        console.warn(`Key down not mapped: ${code}`);
        return;
      }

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

      if (!isKeyboardLockActive && hidKey === keys.MetaLeft) {
        // If the left meta key was just pressed and we're not keyboard locked
        // we'll never see the keyup event because the browser is going to lose
        // focus so set a deferred keyup after a short delay
        setTimeout(() => {
          console.debug(`Forcing the left meta key release`);
          handleKeyPress(hidKey, false);
        }, 100);
      }
    },
    [
      handleKeyPress,
      isKeyboardLockActive,
      isOcrMode,
      isWindowsClient,
      retryBlockedAudio,
      osServices,
      copyFromGuest,
      settings.pasteOnCtrlV,
      settings.pasteOnCtrlShiftV,
      collectTypedText,
    ],
  );

  const keyUpHandler = useCallback(
    async (e: KeyboardEvent) => {
      if (isOcrMode) return; // Let OCR overlay handle keys
      // The clipboard and paste chords and typed characters never reached the
      // target on keydown.
      const chord = clipboardChord(e, {
        osServices,
        pasteOnCtrlV: settings.pasteOnCtrlV,
        pasteOnCtrlShiftV: settings.pasteOnCtrlShiftV,
      });
      if (chord || isTypedCharacter(e)) return;
      e.preventDefault();
      const agent = useAgentStore.getState();
      if (agentWatching(agent)) {
        lastKeyDownRef.current = null;
        return;
      }
      const code = getAdjustedKeyCode(e);
      const hidKey = keys[code];

      if (hidKey === undefined) {
        console.warn(`Key up not mapped: ${code}`);
        return;
      }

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

      console.debug(`Key up: ${hidKey}`);
      handleKeyPress(hidKey, false);
    },
    [
      handleKeyPress,
      isOcrMode,
      isWindowsClient,
      osServices,
      settings.pasteOnCtrlV,
      settings.pasteOnCtrlShiftV,
    ],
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

  // Pastes this browser's clipboard into the target; inputs and popovers keep
  // theirs. A paste event comes from a paste chord left to its default action
  // above, from the browser's Edit or context menu, or from a dictation tool.
  //
  // While the video is used the hidden text input holds the focus, so most
  // pastes land there. One that no paste chord asked for is left to the
  // browser: that field types it, and the text stays there for a moment
  // because a dictation tool may read it back to confirm the paste landed
  // before it restores the clipboard. A paste chord's paste is taken here,
  // as is any paste on the document itself: an OS Services clipboard takes
  // the text whole, and without one it is typed at once, except after the
  // Ctrl+Shift+V chord with its paste switch off, which opens the paste
  // popover so the layout check shows before anything is typed.
  const pasteHandler = useCallback(
    (e: ClipboardEvent) => {
      if (isOcrMode) return;
      const chord = pendingPasteChord.current;
      pendingPasteChord.current = null;
      const target = e.target as HTMLElement | null;
      if (target?.id === targetTextInputId) {
        if (!chord) return;
      } else if (isEditableTarget(target) || target?.closest("[data-headlessui-state]")) {
        return;
      }
      e.preventDefault();
      if (agentWatching(useAgentStore.getState())) return;
      const text = e.clipboardData?.getData("text/plain") ?? "";
      if (!text) {
        notifications.error(m.clipboard_paste_empty());
        return;
      }
      void pasteViaGuest(text).then(result => {
        if (result !== "unavailable") return;
        if (chord === "popover") setPendingPasteText(text);
        else typeIntoTarget(text);
      });
    },
    [isOcrMode, pasteViaGuest, setPendingPasteText, typeIntoTarget],
  );

  // Setup Keyboard Events
  useEffect(
    function setupKeyboardEvents() {
      const abortController = new AbortController();
      const signal = abortController.signal;

      document.addEventListener("keydown", keyDownHandler, { signal });
      document.addEventListener("keyup", keyUpHandler, { signal });
      document.addEventListener("paste", pasteHandler, { signal });

      const resetKeyboard = () => {
        if (!agentWatching(useAgentStore.getState())) void resetKeyboardState();
      };
      window.addEventListener("blur", resetKeyboard, { signal });
      document.addEventListener("visibilitychange", resetKeyboard, { signal });

      return () => {
        abortController.abort();
      };
    },
    [keyDownHandler, keyUpHandler, pasteHandler, resetKeyboardState],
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

      // A click on the video must not take the focus from the hidden text
      // input (its default mousedown action would), so it stays there.
      if (!isPhone) {
        videoElmRefValue.addEventListener(
          "mousedown",
          e => {
            e.preventDefault();
            focusTextInput();
          },
          { signal },
        );
      }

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
      isPhone,
      focusTextInput,
      updateVideoSizeStore,
    ],
  );

  // Setup Mouse Events
  useEffect(
    function setMouseModeEventListeners() {
      const videoElmRefValue = videoElm.current;
      if (!videoElmRefValue) return;

      const isRelativeMouseMode = mouseMode === "relative";
      const sendMouse = (e: MouseEvent) =>
        isRelativeMouseMode || document.pointerLockElement
          ? relMouseMoveHandler(e)
          : absMouseMoveHandler(e);

      const mouseHandler = (e: MouseEvent) => {
        const agent = useAgentStore.getState();
        if (agentWatching(agent) && !dragInProgressRef.current) {
          if (e.type === "pointerdown") agent.noteBlockedInput();
          return;
        }
        if (!isRelativeMouseMode && "pointerType" in e && e.pointerType === "touch") return;
        dragInProgressRef.current = e.buttons !== 0;
        sendMouse(e);
      };

      const wheelHandler = (e: WheelEvent) => {
        const agent = useAgentStore.getState();
        if (agentWatching(agent)) return;
        mouseWheelHandler(e);
      };

      const abortController = new AbortController();
      const signal = abortController.signal;

      videoElmRefValue.addEventListener("mousemove", mouseHandler, { signal });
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
            if (isPointerLockPossible && !isPointerLockActive && !document.pointerLockElement) {
              requestPointerLock();
            }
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
        abortController.abort();
      };
    },
    [
      hdmiError,
      isPointerLockActive,
      isPointerLockPossible,
      requestPointerLock,
      absMouseMoveHandler,
      relMouseMoveHandler,
      mouseWheelHandler,
      resetMousePosition,
      mouseMode,
    ],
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
    showDiagnosis ||
    isVideoLoading ||
    hdmiError ||
    hasConnectionIssues ||
    peerConnectionState !== "connected";
  const videoShown = !videoHidden && !heldByKvm;
  const setVideoShown = useAgentStore(state => state.setVideoShown);
  useEffect(() => {
    setVideoShown(videoShown);
    return () => setVideoShown(false);
  }, [videoShown, setVideoShown]);

  const showPointerLockBanner =
    isPointerLockPossible &&
    isFullscreen &&
    !isPointerLockActive &&
    isPlaying &&
    videoWidth > 0 &&
    videoHeight > 0 &&
    !hdmiError &&
    !watching &&
    !showSourceSwitchOverlay &&
    !updatePausesVideo &&
    !downloadPausesVideo;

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
          <fieldset disabled={peerConnection?.connectionState !== "connected"} className="contents">
            <Actionbar requestFullscreen={requestFullscreen} />
            <MacroBar />
          </fieldset>
        </div>
      </div>

      <div ref={containerRef} className="row-start-2 h-full overflow-hidden">
        <div className="relative h-full">
          <div
            className={cx(
              "absolute inset-0 z-0 bg-blue-50/40 opacity-80 dark:bg-slate-800/40",
              "bg-[radial-gradient(var(--color-blue-300)_0.5px,transparent_0.5px),radial-gradient(var(--color-blue-300)_0.5px,transparent_0.5px)] dark:bg-[radial-gradient(var(--color-slate-700)_0.5px,transparent_0.5px),radial-gradient(var(--color-slate-700)_0.5px,transparent_0.5px)]",
              "bg-position-[0_0,10px_10px]",
              "bg-size-[20px_20px]",
            )}
          />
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
                      <TargetTextInput onText={takeInsertedText} />
                      <OcrOverlay />
                      <AgentVideoOverlay />
                      <VideoTouch
                        video={videoElm}
                        enabled={mouseMode === "absolute" && !isOcrMode && !watching}
                        send={absMouseMoveHandler}
                      />
                      {peerConnection?.connectionState == "connected" && !hasConnectionIssues && (
                        <div
                          style={{ animationDuration: "500ms" }}
                          className="pointer-events-none absolute inset-0 flex animate-slideUpFade items-center justify-center"
                        >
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
                    </div>
                  </div>
                  <VirtualKeyboard />
                </div>
              </div>
            </div>
          </div>
        </div>
      </div>
      {!hideStatusBar && !(isPhone && isVirtualKeyboardEnabled) && (
        <div className="row-start-3">
          <InfoBar />
        </div>
      )}
    </div>
  );
}
