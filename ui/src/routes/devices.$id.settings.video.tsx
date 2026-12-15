import { useCallback, useEffect, useState } from "react";

import { useCapability, useSettingsStore, VideoScaling } from "@hooks/stores";
import { Button } from "@components/Button";
import { TextAreaWithLabel } from "@components/TextArea";
import { JsonRpcResponse, useJsonRpc } from "@/hooks/useJsonRpc";
import { CenteredSlider } from "@components/CenteredSlider";
import { CopyButton } from "@components/CopyButton";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { Select } from "@components/Select";
import { SettingsSection } from "@components/SettingsSection";
import Switch from "@components/Switch";
import notifications from "@/notifications";
import { isLinuxDesktop } from "@/utils";
import { m } from "@localizations/messages.js";

interface EDIDPreset {
  name: string;
  edid: string;
}

const streamQualityOptions = [
  { value: "1", label: m.video_quality_high() },
  { value: "0.5", label: m.video_quality_medium() },
  { value: "0.1", label: m.video_quality_low() },
];

const allCodecOptions = [
  { value: "auto", label: m.video_codec_auto() },
  { value: "h265", label: m.video_codec_h265() },
  { value: "h264", label: m.video_codec_h264() },
];

const h265Supported = (() => {
  // Linux browsers frequently advertise H.265 they cannot actually decode,
  // leaving users stuck on a black "Loading video stream..." screen. See
  // jetkvm/kvm#1413.
  if (isLinuxDesktop()) return false;
  const caps = RTCRtpReceiver.getCapabilities?.("video");
  return caps?.codecs.some(c => c.mimeType === "video/H265") ?? false;
})();

const browserCodecOptions = h265Supported
  ? allCodecOptions
  : allCodecOptions.filter(o => o.value !== "h265");

const formatGain = (value: number) => value.toFixed(2).replace(/0$/, "");

export default function SettingsVideoRoute() {
  const customEdid = useCapability("custom_edid");
  const { send } = useJsonRpc();
  const [streamQuality, setStreamQuality] = useState("1");
  const [streamQualityLoading, setStreamQualityLoading] = useState(true);
  const [codecPreference, setCodecPreference] = useState("auto");
  const [supportedCodecs, setSupportedCodecs] = useState<string[] | null>(null);
  const [codecLoadFailed, setCodecLoadFailed] = useState(false);
  const [codecLoadAttempt, setCodecLoadAttempt] = useState(0);
  const codecOptions = allCodecOptions
    .filter(
      option =>
        option.value === codecPreference ||
        (browserCodecOptions.includes(option) &&
          (option.value === "auto" || supportedCodecs?.includes(option.value))),
    )
    .map(option => ({
      ...option,
      disabled:
        option.value !== "auto" &&
        (!browserCodecOptions.includes(option) || !supportedCodecs?.includes(option.value)),
    }));

  const [disableHostDisplayWhenIdle, setDisableHostDisplayWhenIdle] = useState(false);
  const [disableHostDisplayWhenIdleLoading, setDisableHostDisplayWhenIdleLoading] = useState(true);
  const [customEdidValue, setCustomEdidValue] = useState<string | null>(null);
  const [edid, setEdid] = useState<string | null>(null);
  const [edidLoading, setEdidLoading] = useState(true);
  // The device owns the preset list, so the UI has no copy of it.
  const [edidPresets, setEdidPresets] = useState<EDIDPreset[]>([]);
  const { debugMode } = useSettingsStore();
  // Video enhancement settings from store
  const {
    videoSaturation,
    setVideoSaturation,
    videoBrightness,
    setVideoBrightness,
    videoContrast,
    setVideoContrast,
    videoScaling,
    setVideoScaling,
  } = useSettingsStore();

  useEffect(() => {
    let active = true;
    setSupportedCodecs(null);
    setCodecLoadFailed(false);
    const timeout = window.setTimeout(() => setCodecLoadFailed(true), 10000);
    void send("getSupportedVideoCodecs", {}, (resp: JsonRpcResponse) => {
      if (!active) return;
      window.clearTimeout(timeout);
      if (
        "error" in resp ||
        !Array.isArray(resp.result) ||
        !resp.result.every(codec => typeof codec === "string")
      ) {
        setCodecLoadFailed(true);
        return;
      }
      setCodecLoadFailed(false);
      setSupportedCodecs(resp.result as string[]);
    });
    return () => {
      active = false;
      window.clearTimeout(timeout);
    };
  }, [send, codecLoadAttempt]);

  useEffect(() => {
    void send("getStreamQualityFactor", {}, (resp: JsonRpcResponse) => {
      setStreamQualityLoading(false);
      if ("error" in resp) return;
      setStreamQuality(String(resp.result as number));
    });

    void send("getVideoCodecPreference", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return;
      const codec = resp.result as string;
      const isAvailable = allCodecOptions.some(o => o.value === codec);
      setCodecPreference(isAvailable ? codec : "auto");
    });

    void send("getHostDisplayIdleMode", {}, (resp: JsonRpcResponse) => {
      setDisableHostDisplayWhenIdleLoading(false);
      if ("error" in resp) return;
      const result = resp.result as { enabled: boolean };
      setDisableHostDisplayWhenIdle(result.enabled);
    });
  }, [send]);

  useEffect(() => {
    let active = true;
    setEdidLoading(true);
    // Classify the current value only after the device's preset list arrives.
    void send("getEDIDPresets", {}, (resp: JsonRpcResponse) => {
      if (!active) return;
      if ("error" in resp) {
        setEdidLoading(false);
        notifications.error(
          m.video_failed_get_edid({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      const presets = resp.result as EDIDPreset[];
      setEdidPresets(presets);
      void send("getEDID", {}, (resp: JsonRpcResponse) => {
        if (!active) return;
        setEdidLoading(false);
        if ("error" in resp) {
          notifications.error(
            m.video_failed_get_edid({ error: resp.error.data || m.unknown_error() }),
          );
          return;
        }
        const value = resp.result as string;
        const preset = presets.find(p => p.edid.toLowerCase() === value.toLowerCase());
        setEdid(preset?.edid ?? "custom");
        setCustomEdidValue(preset ? null : value);
      });
    });
    return () => {
      active = false;
    };
  }, [send]);

  const handleStreamQualityChange = (factor: string) => {
    setStreamQualityLoading(true);
    void send("setStreamQualityFactor", { factor: Number(factor) }, (resp: JsonRpcResponse) => {
      setStreamQualityLoading(false);
      if ("error" in resp) {
        notifications.error(
          m.video_failed_set_stream_quality({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }

      notifications.success(
        m.video_stream_quality_set({
          quality: streamQualityOptions.find(x => x.value === factor)?.label || "Unknown",
        }),
      );
      setStreamQuality(factor);
    });
  };

  const handleCodecChange = (codec: string) => {
    if (codec === codecPreference) return;
    void send("setVideoCodecPreference", { codec }, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.video_failed_set_codec({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      // Full page reload to renegotiate WebRTC with the new codec.
      window.location.reload();
    });
  };

  const handleDisableHostDisplayWhenIdleChange = (enabled: boolean) => {
    const previous = disableHostDisplayWhenIdle;
    setDisableHostDisplayWhenIdle(enabled);
    setDisableHostDisplayWhenIdleLoading(true);
    void send("setHostDisplayIdleMode", { enabled }, (resp: JsonRpcResponse) => {
      setDisableHostDisplayWhenIdleLoading(false);
      if ("error" in resp) {
        setDisableHostDisplayWhenIdle(previous);
        notifications.error(
          m.video_idle_display_failed({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }

      notifications.success(
        enabled ? m.video_idle_display_enabled() : m.video_idle_display_disabled(),
      );
    });
  };

  const handleEDIDChange = (newEdid: string) => {
    const matched = edidPresets.find(p => p.edid.toLowerCase() === newEdid.toLowerCase());
    setEdidLoading(true);
    void send("setEDID", { edid: newEdid }, (resp: JsonRpcResponse) => {
      setEdidLoading(false);
      if ("error" in resp) {
        notifications.error(
          m.video_failed_set_edid({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      setEdid(matched?.edid ?? "custom");
      setCustomEdidValue(matched ? null : newEdid);
      notifications.success(
        m.video_edid_set_success({
          edid: matched?.name ?? "the custom EDID",
        }),
      );
    });
  };

  const [debugInfo, setDebugInfo] = useState<string | null>(null);
  const [debugInfoLoading, setDebugInfoLoading] = useState(false);
  const getDebugInfo = useCallback(() => {
    setDebugInfoLoading(true);
    void send("getVideoLogStatus", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.video_failed_get_debug_info({ error: resp.error.data || m.unknown_error() }),
        );
        setDebugInfoLoading(false);
        return;
      }
      const data = resp.result as string;
      setDebugInfo(
        data
          .split("\n")
          .map(line => line.trim().replace(/^\[\s*\d+\.\d+\]\s*/, ""))
          .join("\n"),
      );
      setDebugInfoLoading(false);
    });
  }, [send]);

  return (
    <>
      <SettingsPageHeader title={m.video_title()} description={m.video_description()} />

      <SettingsSection>
        <SettingsItem
          title={m.video_stream_quality_title()}
          description={m.video_stream_quality_description()}
          loading={streamQualityLoading}
        >
          <Select
            size="SM"
            disabled={streamQualityLoading}
            value={streamQuality}
            options={streamQualityOptions}
            onChange={next => handleStreamQualityChange(next)}
          />
        </SettingsItem>

        <SettingsItem
          title={m.video_codec_title()}
          description={m.video_codec_description()}
          loading={supportedCodecs === null && !codecLoadFailed}
          action={
            codecLoadFailed ? (
              <Button
                data-testid="video-codec-retry"
                size="SM"
                theme="light"
                text={m.retry()}
                onClick={() => setCodecLoadAttempt(attempt => attempt + 1)}
              />
            ) : undefined
          }
        >
          <Select
            size="SM"
            data-testid="video-codec-select"
            value={codecPreference}
            options={codecOptions}
            disabled={supportedCodecs === null}
            onChange={next => handleCodecChange(next)}
          />
        </SettingsItem>

        <SettingsItem title={m.video_scaling_title()} description={m.video_scaling_description()}>
          <Select
            size="SM"
            data-testid="video-scaling-select"
            value={videoScaling}
            options={[
              { value: "fit", label: m.video_scaling_fit() },
              { value: "actual", label: m.video_scaling_actual() },
            ]}
            onChange={next => setVideoScaling(next as VideoScaling)}
          />
        </SettingsItem>
      </SettingsSection>

      <SettingsSection
        title={m.video_enhancement_title()}
        description={m.video_enhancement_description()}
        action={{
          text: m.video_reset_to_default(),
          onClick: () => {
            setVideoSaturation(1);
            setVideoBrightness(1);
            setVideoContrast(1);
          },
        }}
      >
        <SettingsItem
          title={m.video_saturation_title()}
          description={m.video_saturation_description({ value: formatGain(videoSaturation) })}
        >
          <CenteredSlider
            min={0.5}
            max={2}
            value={videoSaturation}
            valueText={m.video_saturation_description({ value: formatGain(videoSaturation) })}
            onChange={setVideoSaturation}
            className="w-40"
          />
        </SettingsItem>

        <SettingsItem
          title={m.video_brightness_title()}
          description={m.video_brightness_description({ value: formatGain(videoBrightness) })}
        >
          <CenteredSlider
            min={0.5}
            max={1.5}
            value={videoBrightness}
            valueText={m.video_brightness_description({ value: formatGain(videoBrightness) })}
            onChange={setVideoBrightness}
            className="w-40"
          />
        </SettingsItem>

        <SettingsItem
          title={m.video_contrast_title()}
          description={m.video_contrast_description({ value: formatGain(videoContrast) })}
        >
          <CenteredSlider
            min={0.5}
            max={2}
            value={videoContrast}
            valueText={m.video_contrast_description({ value: formatGain(videoContrast) })}
            onChange={setVideoContrast}
            className="w-40"
          />
        </SettingsItem>
      </SettingsSection>

      <SettingsSection>
        <SettingsItem
          title={m.video_edid_title()}
          description={m.video_edid_description()}
          loading={edidLoading}
        >
          <Select
            size="SM"
            disabled={edidLoading || edid === null}
            data-testid="edid-select"
            value={edid || ""}
            onChange={next => {
              if (next === "custom") {
                setEdid("custom");
                setCustomEdidValue("");
              } else {
                handleEDIDChange(next);
              }
            }}
            options={[
              ...edidPresets.map(p => ({ value: p.edid, label: p.name })),
              ...(customEdid ? [{ value: "custom", label: m.video_edid_custom() }] : []),
            ]}
          />
        </SettingsItem>
        {customEdid && customEdidValue !== null && (
          <>
            <div className="space-y-3">
              <SettingsItem
                title={m.video_custom_edid_title()}
                description={m.video_custom_edid_description()}
              />
              <TextAreaWithLabel
                label={m.video_edid_file_label()}
                placeholder="00F..."
                rows={3}
                value={customEdidValue}
                disabled={edidLoading}
                onChange={e => setCustomEdidValue(e.target.value)}
              />
            </div>
            <div className="flex gap-x-2">
              <Button
                size="SM"
                theme="primary"
                text={m.video_set_custom_edid()}
                loading={edidLoading}
                disabled={edidLoading}
                onClick={() => handleEDIDChange(customEdidValue)}
              />
              <Button
                size="SM"
                theme="light"
                text={m.video_restore_to_default()}
                loading={edidLoading}
                disabled={edidLoading || !edidPresets.length}
                onClick={() => handleEDIDChange(edidPresets[0].edid)}
              />
            </div>
          </>
        )}
        <SettingsItem
          title={m.video_idle_display_title()}
          description={m.video_idle_display_description()}
          loading={disableHostDisplayWhenIdleLoading}
        >
          <Switch
            checked={disableHostDisplayWhenIdle}
            disabled={disableHostDisplayWhenIdleLoading}
            onChange={e => handleDisableHostDisplayWhenIdleChange(e.target.checked)}
          />
        </SettingsItem>
      </SettingsSection>

      {debugMode && (
        <SettingsSection>
          <SettingsItem
            title={m.video_debugging_info_title()}
            description={m.video_debugging_info_description()}
            action={
              <Button
                size="SM"
                theme="light"
                text={m.video_get_debugging_info()}
                loading={debugInfoLoading}
                disabled={debugInfoLoading}
                onClick={() => {
                  getDebugInfo();
                }}
              />
            }
          />
          {debugInfo && (
            <div className="relative">
              <CopyButton text={debugInfo} className="absolute top-2.5 right-3" />
              <pre className="max-h-64 overflow-y-auto pr-9 font-mono text-xs whitespace-pre-wrap text-ink-muted">
                {debugInfo}
              </pre>
            </div>
          )}
        </SettingsSection>
      )}
    </>
  );
}
