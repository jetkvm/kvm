import { useState } from "react";

import { Button } from "@components/Button";
import { Checkbox } from "@components/Checkbox";
import DiagnosisCard from "@components/DiagnosisCard";
import { Select } from "@components/Select";
import { SettingsSection } from "@components/SettingsSection";
import { cx } from "@/cva.config";
import { cases, healthy } from "@/diagnosis/cases";
import { diagnose, WAIT_LIMIT_MS, type Facts } from "@/diagnosis/diagnose";
import { runSelfTest, type SelfTestResult } from "@/diagnosis/selfTest";
import { VideoFrame } from "@/lab/VideoFrame";

type FactValue = Facts[keyof Facts];

const booleans: FactValue[] = [true, false];
const nullableBooleans: FactValue[] = [true, false, null];

const controls: { key: keyof Facts; values: FactValue[] }[] = [
  { key: "mode", values: ["local", "cloud"] },
  { key: "browser", values: ["chrome", "edge", "firefox", "safari", "other"] },
  { key: "linux", values: booleans },
  { key: "addressIsIp", values: booleans },
  { key: "webrtcSupported", values: booleans },
  { key: "h264Supported", values: booleans },
  { key: "computerOnline", values: booleans },
  { key: "socketOpen", values: booleans },
  { key: "httpReachable", values: nullableBooleans },
  { key: "cloudOnline", values: nullableBooleans },
  { key: "answerState", values: ["none", "accepted", "rejected"] },
  { key: "reachedThroughOtherAddress", values: nullableBooleans },
  { key: "selfTestConnected", values: nullableBooleans },
  { key: "selfTestH264", values: nullableBooleans },
  { key: "iceWasConnected", values: booleans },
  { key: "peerConnected", values: booleans },
  { key: "hdmiState", values: ["ready", "no_signal", "no_lock", "out_of_range", "connecting"] },
  {
    key: "usbState",
    values: ["configured", "suspended", "not attached", "attached", "addressed"],
  },
  { key: "edidIsDefault", values: nullableBooleans },
  { key: "receivingBytes", values: booleans },
  { key: "decodingFrames", values: booleans },
  { key: "codec", values: ["H.264", "H.265", null] },
  { key: "videoPlaying", values: booleans },
  { key: "playError", values: [null, "NotAllowedError", "AbortError"] },
  { key: "msWaiting", values: [0, WAIT_LIMIT_MS] },
];

export default function PlaygroundRoute() {
  const [selected, setSelected] = useState(1);
  const [edits, setEdits] = useState<Partial<Facts>>({});
  const [switching, setSwitching] = useState(false);
  const [selfTest, setSelfTest] = useState<SelfTestResult | "running" | null>(null);
  const caseFacts: Facts = { ...healthy, ...cases[selected].facts };
  const facts: Facts = { ...caseFacts, ...edits };
  const diagnosis = diagnose(facts);
  const editCount = Object.keys(edits).length;

  return (
    <div className="grid h-full min-h-screen grid-cols-[264px_1fr] bg-canvas text-[13px] text-ink">
      <nav className="space-y-0.5 overflow-y-auto border-r border-line p-2">
        {cases.map((c, index) => (
          <Button
            key={c.name}
            size="SM"
            theme={index === selected ? "light" : "blank"}
            fullWidth
            textAlign="left"
            text={c.name}
            onClick={() => {
              setSelected(index);
              setEdits({});
            }}
          />
        ))}
      </nav>

      <main className="grid content-start gap-6 overflow-y-auto p-4 lg:grid-cols-[minmax(0,1fr)_320px]">
        <div className="space-y-4">
          <div className="max-w-4xl">
            <VideoFrame>
              {diagnosis.status === "ok" ? (
                <div className="flex h-full items-center justify-center bg-surface text-lg text-ink-subtle">
                  No card. The video shows.
                </div>
              ) : (
                <DiagnosisCard
                  diagnosis={diagnosis}
                  onAction={() => undefined}
                  busy={switching ? { action: "edidSweep", text: "Profile 2 of 5" } : undefined}
                />
              )}
            </VideoFrame>
          </div>

          <label className="flex items-center gap-x-2 text-ink-muted">
            <Checkbox checked={switching} onChange={event => setSwitching(event.target.checked)} />
            Display profile switch in progress
          </label>

          <pre className="max-w-4xl overflow-x-auto well p-3 font-mono text-xs text-ink-muted">
            {JSON.stringify(diagnosis, null, 2)}
          </pre>
        </div>

        <div className="space-y-6">
          <SettingsSection
            title="Self-test"
            description="A WebRTC connection inside this browser, with an H.264 test video. The result sets the two self-test facts."
          >
            <div className="flex items-center gap-x-3 px-4 py-3">
              <Button
                size="XS"
                theme="light"
                text="Run the self-test"
                loading={selfTest === "running"}
                onClick={() => {
                  setSelfTest("running");
                  void runSelfTest().then(result => {
                    setSelfTest(result);
                    setEdits(current => ({
                      ...current,
                      selfTestConnected: result.connected,
                      selfTestH264: result.h264,
                    }));
                  });
                }}
              />
              {selfTest && selfTest !== "running" && (
                <span className="font-mono text-xs text-ink-muted">
                  connected={String(selfTest.connected)} h264={String(selfTest.h264)}
                </span>
              )}
            </div>
          </SettingsSection>

          <SettingsSection
            title="Facts"
            description="The facts of the selected case. Change a value to see what the page shows."
            action={{
              text: `Reset ${editCount} change${editCount === 1 ? "" : "s"}`,
              disabled: editCount === 0,
              onClick: () => setEdits({}),
            }}
          >
            {controls.map(({ key, values }) => (
              <div key={key} className="flex items-center justify-between gap-x-3 px-4 py-1.5">
                <span
                  className={cx(
                    "min-w-0 truncate font-mono text-xs",
                    key in edits ? "font-semibold text-ink" : "text-ink-muted",
                  )}
                >
                  {key}
                </span>
                <Select
                  size="XS"
                  aria-label={key}
                  className="w-36 shrink-0"
                  fullWidth
                  value={String(values.indexOf(facts[key]))}
                  options={values.map((value, index) => ({
                    value: String(index),
                    label: String(value),
                  }))}
                  onChange={next => {
                    const value = values[Number(next)];
                    setEdits(current => {
                      const rest = { ...current };
                      delete rest[key];
                      return value === caseFacts[key] ? rest : { ...rest, [key]: value };
                    });
                  }}
                />
              </div>
            ))}
          </SettingsSection>
        </div>
      </main>
    </div>
  );
}
