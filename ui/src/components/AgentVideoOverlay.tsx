import { useCallback, useMemo } from "react";

import AgentOverlay from "@components/AgentOverlay";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { useAgentStore, useRTCStore, useVideoStore } from "@hooks/stores";

export default function AgentVideoOverlay() {
  const { videoElement, width, height, clientWidth, clientHeight } = useVideoStore();
  const {
    activity,
    active,
    pointer,
    otherTokens,
    personControl,
    videoShown,
    nudge,
    setPersonControl,
  } = useAgentStore();
  const connected = useRTCStore(state => state.peerConnectionState === "connected");
  const { send } = useJsonRpc();

  const hold = useCallback(
    (held: boolean) => {
      send("setPersonControl", { held }, (resp: JsonRpcResponse) => {
        if (!("error" in resp)) setPersonControl(held);
      });
    },
    [send, setPersonControl],
  );

  const box = useMemo(() => {
    if (!videoElement || !width || !height || !clientWidth || !clientHeight) return undefined;
    const scale = Math.min(videoElement.offsetWidth / width, videoElement.offsetHeight / height);
    const shownWidth = width * scale;
    const shownHeight = height * scale;
    return {
      left: videoElement.offsetLeft + (videoElement.offsetWidth - shownWidth) / 2,
      top: videoElement.offsetTop + (videoElement.offsetHeight - shownHeight) / 2,
      width: shownWidth,
      height: shownHeight,
    };
  }, [videoElement, width, height, clientWidth, clientHeight]);

  if (!videoShown || !box || !connected) return null;

  return (
    <div className="pointer-events-none absolute inset-0">
      <div className="absolute" style={box}>
        <AgentOverlay
          state={personControl ? "person" : active ? "agent" : "idle"}
          kind={activity?.client === "api" ? "api" : "agent"}
          tokenName={activity?.token ?? ""}
          otherTokens={otherTokens}
          lastAction={activity?.action}
          nudge={nudge}
          pointer={pointer}
          onTakeControl={() => hold(true)}
          onResume={() => hold(false)}
        />
      </div>
    </div>
  );
}
