import { PauseIcon } from "@phosphor-icons/react/Pause";
import { PlayIcon } from "@phosphor-icons/react/Play";

import { cx } from "@/cva.config";

export interface AgentPointer {
  x: number;
  y: number;
  clicks: number;
  dragFrom?: { x: number; y: number };
}

interface AgentOverlayProps {
  readonly state: "idle" | "agent" | "person";
  readonly kind?: "agent" | "api";
  readonly tokenName: string;
  readonly otherTokens?: number;
  readonly lastAction?: string;
  readonly pointer?: AgentPointer | null;
  readonly nudge?: number;
  readonly onTakeControl: () => void;
  readonly onResume: () => void;
}

const agentAccent = "#7c3aed";
const personAccent = "#475569";

export default function AgentOverlay({
  state,
  kind = "agent",
  tokenName,
  otherTokens = 0,
  lastAction,
  pointer,
  nudge = 0,
  onTakeControl,
  onResume,
}: AgentOverlayProps) {
  const visible = state !== "idle";
  const person = state === "person";
  const color = person ? personAccent : agentAccent;
  const tokens = `${tokenName}${otherTokens > 0 ? ` +${otherTokens}` : ""}`;
  const label = person
    ? "You have control"
    : `${kind === "api" ? "Token" : "Agent"} has control · ${tokens}`;

  return (
    <div
      aria-hidden={!visible}
      style={{ "--agent": color } as React.CSSProperties}
      className={cx(
        "pointer-events-none absolute inset-0 z-20 overflow-hidden rounded-md transition-opacity duration-500",
        visible ? "opacity-100" : "opacity-0",
      )}
    >
      <div
        className={cx(
          "absolute inset-0 rounded-md border-2 border-(--agent) shadow-[inset_0_0_24px_-6px_var(--agent)] transition-opacity duration-300",
          person && "opacity-0",
        )}
      />

      <div
        className={cx(
          "absolute top-0 left-1/2 flex h-9 max-w-[calc(100%-2rem)] -translate-x-1/2 items-center gap-x-2 rounded-b-md bg-(--agent) pr-1 pl-3 text-xs text-white shadow-md transition-colors duration-300",
          !person && "w-[30rem]",
          person && "opacity-80 hover:opacity-100",
          visible && "pointer-events-auto",
        )}
        onKeyDown={event => event.stopPropagation()}
        onKeyUp={event => event.stopPropagation()}
      >
        <span className="relative flex h-2 w-2 shrink-0">
          {visible && !person && (
            <span className="absolute inline-flex h-full w-full animate-ping rounded-full bg-white opacity-70" />
          )}
          <span className="relative inline-flex h-2 w-2 rounded-full bg-white" />
        </span>
        <span className={cx("shrink-0 truncate font-semibold", person ? "pr-2" : "max-w-[45%]")}>
          {label}
        </span>
        {!person && (
          <span className="min-w-0 grow truncate border-l border-white/30 pl-2 text-white/85">
            {lastAction}
          </span>
        )}
        <span className="relative shrink-0">
          {nudge > 0 && !person && (
            <span
              key={nudge}
              className="absolute -inset-1 animate-agentFade rounded-md ring-4 ring-white"
            />
          )}
          <button
            type="button"
            disabled={!visible}
            onClick={event => {
              event.currentTarget.blur();
              (person ? onResume : onTakeControl)();
            }}
            className="relative flex h-7 w-32 items-center justify-center gap-x-1.5 rounded-sm bg-white text-xs font-semibold text-(--agent) shadow-sm hover:bg-white/90 active:bg-white/80"
          >
            {person ? <PlayIcon className="h-3.5 w-3.5" /> : <PauseIcon className="h-3.5 w-3.5" />}
            {person ? "Resume" : "Take control"}
          </button>
        </span>
      </div>

      {pointer?.dragFrom && !person && (
        <div key={pointer.clicks} className="absolute inset-0">
          <svg
            viewBox="0 0 100 100"
            preserveAspectRatio="none"
            className="absolute inset-0 h-full w-full overflow-visible"
          >
            <line
              x1={pointer.dragFrom.x * 100}
              y1={pointer.dragFrom.y * 100}
              x2={pointer.x * 100}
              y2={pointer.y * 100}
              pathLength={1}
              strokeDasharray={1}
              stroke="var(--agent)"
              strokeWidth={4}
              strokeLinecap="round"
              vectorEffect="non-scaling-stroke"
              className="animate-agentTrail motion-reduce:animate-agentFade"
            />
          </svg>
          <span
            style={{ left: `${pointer.dragFrom.x * 100}%`, top: `${pointer.dragFrom.y * 100}%` }}
            className="absolute -mt-2 -ml-2 h-4 w-4 animate-agentFade rounded-full border-2 border-white bg-(--agent) [animation-duration:2.5s]"
          />
        </div>
      )}

      {pointer && !person && (
        <div
          style={{ left: `${pointer.x * 100}%`, top: `${pointer.y * 100}%` }}
          className={cx(
            "absolute transition-[left,top,opacity] duration-200 ease-out motion-reduce:transition-none",
          )}
        >
          {pointer.clicks > 0 && (
            <span
              key={pointer.clicks}
              className="absolute -top-10 -left-10 h-20 w-20 animate-agentClick rounded-full border-4 border-(--agent) bg-(--agent)/20 motion-reduce:animate-agentFade"
            />
          )}
          <svg
            width="20"
            height="20"
            viewBox="0 0 19 19"
            className="absolute -top-0.5 -left-0.5 drop-shadow-md"
          >
            <path
              d="M3 3 L7.4 15.6 L9.9 9.9 L15.6 7.4 Z"
              fill="white"
              stroke="white"
              strokeWidth="4.4"
              strokeLinejoin="round"
            />
            <path
              d="M3 3 L7.4 15.6 L9.9 9.9 L15.6 7.4 Z"
              fill="var(--agent)"
              stroke="var(--agent)"
              strokeWidth="2"
              strokeLinejoin="round"
            />
          </svg>
          <span
            className={cx(
              "absolute max-w-48 truncate rounded-sm bg-(--agent) px-2 py-1 text-xs leading-none font-semibold whitespace-nowrap text-white shadow-md ring-1 ring-white/70",
              pointer.y > 0.9 ? "bottom-1" : "top-5",
              pointer.x > 0.85 ? "right-1" : "left-4",
            )}
          >
            {tokenName}
          </span>
        </div>
      )}
    </div>
  );
}
