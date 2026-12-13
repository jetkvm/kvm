import { useEffect, useRef, useState } from "react";
import { useRTCStore } from "@hooks/stores";
import { LuHdmiPort, LuSettings2 } from "react-icons/lu";

import { m } from "@localizations/messages.js";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { Button } from "@components/Button";
import Card from "@components/Card";
import { InputFieldWithLabel } from "@components/InputField";
import LoadingSpinner from "@components/LoadingSpinner";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import notifications from "@/notifications";

interface HdmiSwitchState {
  activeInput: number; // 0-based index into labels, -1 = unknown
  online: boolean;
  portCount: number;
}

interface HdmiSwitchConfig {
  host: string;
  port: number;
  port_count: number;
  labels: string[];
}

// clampPortCount coerces the free-text port count draft to the supported range
// without clamping empties to 1 mid-edit.
function clampPortCount(value: string): number {
  const parsed = Number.parseInt(value, 10);
  if (Number.isNaN(parsed)) return 1;
  return Math.max(1, Math.min(16, parsed));
}

function normalizeLabels(labels: string[], portCount: number): string[] {
  return Array.from({ length: portCount }, (_, i) => {
    const label = labels[i];
    if (label === undefined || label === "") return `PC${i + 1}`;
    return label;
  });
}

export function HdmiSwitchControl() {
  const [hdmiSwitchState, setHdmiSwitchState] = useState<HdmiSwitchState | null>(null);
  const [config, setConfig] = useState<HdmiSwitchConfig | null>(null);
  const [isEditingSettings, setIsEditingSettings] = useState(false);
  const [editedConfig, setEditedConfig] = useState<HdmiSwitchConfig | null>(null);
  const [pendingInput, setPendingInput] = useState<number | null>(null);
  const [isSaving, setIsSaving] = useState(false);
  const [portCountDraft, setPortCountDraft] = useState("");
  // Counts state pushes that land while the initial getHdmiSwitchState request
  // is in flight, so an older snapshot cannot overwrite a newer push.
  const stateEventSeq = useRef(0);
  // Identifies the save whose reply is allowed to update the form.
  const saveSeq = useRef(0);
  // True from the moment a save is sent until its reply settles, so a config
  // read cannot install the snapshot of a save that is still in flight.
  const isSavingRef = useRef(false);
  // Set when another client publishes a configuration while our save is in
  // flight: our reply is then no longer the committed configuration.
  const configEventDuringSave = useRef(false);
  // True while the committed configuration is being re-read after a save whose
  // reply was superseded: the draft must not be seeded from the pre-save values
  // in the meantime.
  const [isReconciling, setIsReconciling] = useState(false);
  // Identifies the reconciliation read allowed to release Settings, so an
  // obsolete reply cannot enable the panel while a newer read is pending.
  const reconcileSeq = useRef(0);
  const rpcDataChannel = useRTCStore(state => state.rpcDataChannel);

  // Requests accepted by a channel that is then replaced never settle (the RPC
  // hook does not invoke callbacks on channel close), and a reply from a
  // superseded request must not be applied later. Keyed on the channel object
  // only: a failsafe-mode change also replaces `send` but leaves in-flight
  // requests valid.
  useEffect(() => {
    saveSeq.current += 1;
    reconcileSeq.current += 1;
    isSavingRef.current = false;
    configEventDuringSave.current = false;
    setIsReconciling(false);
    setPendingInput(null);
    setIsSaving(false);
  }, [rpcDataChannel]);

  const { send } = useJsonRpc(function onRequest(resp) {
    if (resp.method === "hdmiSwitchState") {
      stateEventSeq.current += 1;
      setHdmiSwitchState(resp.params as HdmiSwitchState);
      return;
    }
    if (resp.method === "hdmiSwitchConfig") {
      // Another client (HTTP API or a second browser) replaced the
      // configuration. A save of ours is authoritative while it runs, and
      // adopting the event now would overwrite its reply with the pre-save
      // settings — but the save's reply is not necessarily the committed
      // configuration either, because that client may have committed after
      // ours. Remember that this happened and reconcile from the server once
      // the save settles.
      if (isSavingRef.current) {
        configEventDuringSave.current = true;
        return;
      }
      saveSeq.current += 1;
      reconcileSeq.current += 1;
      setIsReconciling(false);
      setConfig(resp.params as HdmiSwitchConfig);
    }
  });

  // Request initial state and config
  useEffect(() => {
    const seqAtRequest = stateEventSeq.current;
    // Capture the save sequence before requesting: a save that completes while
    // this read is in flight is newer than the snapshot being returned, and
    // must not be replaced by it.
    const saveSeqAtRequest = saveSeq.current;
    send("getHdmiSwitchState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.hdmi_switch_get_state_error({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      // A push that arrived after this request was sent is newer than the
      // snapshot being returned; keep the push.
      if (stateEventSeq.current !== seqAtRequest) return;
      setHdmiSwitchState(resp.result as HdmiSwitchState);
    });
    send("getHdmiSwitchConfig", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.hdmi_switch_get_config_error({ error: resp.error.data || m.unknown_error() }),
        );
        return;
      }
      // A read superseded by a save must not install its snapshot: the config
      // it returns was captured before (or during) that save, so the panel would
      // show settings the device never accepted. Reads issued after the save
      // settles fetch the configuration the device actually kept.
      if (isSavingRef.current || saveSeq.current !== saveSeqAtRequest) return;
      setConfig(resp.result as HdmiSwitchConfig);
    });
  }, [send]);

  const handleSwitchInput = (input: number) => {
    if (!config) return;
    setPendingInput(input);
    void send("setHdmiSwitchInput", { input }, (resp: JsonRpcResponse) => {
      setPendingInput(null);
      if ("error" in resp) {
        notifications.error(
          m.hdmi_switch_switch_error({
            port: config.labels[input] || `PC${input + 1}`,
            error: resp.error.data || m.unknown_error(),
          }),
        );
      }
    }).then(sent => {
      // send() returns false without invoking the callback when the RPC channel
      // is not open; release the pending state instead of leaving every port
      // button disabled until the panel is remounted.
      if (!sent) setPendingInput(null);
    });
  };

  const handleEditSettings = () => {
    // A pending reconciliation means config still holds the pre-save values;
    // seeding a draft from it would offer stale host, port and labels.
    if (!config || isReconciling) return;
    setEditedConfig({ ...config, labels: [...config.labels] });
    setPortCountDraft(String(config.port_count));
    setIsEditingSettings(true);
  };

  const handleSaveSettings = () => {
    // A pending reconciliation read is what tells us which configuration the
    // device kept; retrying now would start a save that invalidates it, leaving
    // the panel on values the device replaced.
    if (!editedConfig || isSaving || isReconciling) return;
    // Normalize the count and labels only now, so a half-typed count or a
    // temporary shrink does not discard the labels the user already entered.
    const portCount = clampPortCount(portCountDraft);
    const payload: HdmiSwitchConfig = {
      ...editedConfig,
      port_count: portCount,
      labels: normalizeLabels(editedConfig.labels, portCount),
    };
    // RPC handlers run concurrently and their replies can arrive out of order,
    // so a second save must not start while the first is in flight: the older
    // reply could otherwise overwrite the newer configuration in the UI. The
    // sequence number also discards replies from a save the channel replaced.
    const seq = ++saveSeq.current;
    isSavingRef.current = true;
    setIsSaving(true);
    // Settling bumps the sequence so a config read that captured the in-flight
    // save (and would otherwise look current) is discarded, and clears the flag
    // that rejects reads issued while the save was running.
    const settleSave = () => {
      isSavingRef.current = false;
      saveSeq.current += 1;
      reconcileSeq.current += 1;
      setIsReconciling(false);
      setIsSaving(false);
    };
    // Reconcile with the committed configuration instead of trusting our own
    // reply: another client may have committed after we did, in which case only
    // a read tells us what the device actually kept.
    const refreshConfig = () => {
      setIsReconciling(true);
      const reconcileId = ++reconcileSeq.current;
      const saveSeqAtRequest = saveSeq.current;
      // Release on every path that ends *this* read, including an error and a
      // request that was never sent, so Settings cannot stay disabled — but
      // never on behalf of a read a newer one already replaced.
      const release = () => {
        if (reconcileSeq.current === reconcileId) setIsReconciling(false);
      };
      void send("getHdmiSwitchConfig", {}, (resp: JsonRpcResponse) => {
        release();
        if ("error" in resp) return;
        if (isSavingRef.current || saveSeq.current !== saveSeqAtRequest) return;
        setConfig(resp.result as HdmiSwitchConfig);
      }).then(sent => {
        if (!sent) release();
      });
    };
    void send("setHdmiSwitchConfig", { config: payload }, (resp: JsonRpcResponse) => {
      if (seq !== saveSeq.current) return;
      const superseded = configEventDuringSave.current;
      configEventDuringSave.current = false;
      settleSave();
      if ("error" in resp) {
        notifications.error(
          m.hdmi_switch_set_config_error({ error: resp.error.data || m.unknown_error() }),
        );
        if (superseded) refreshConfig();
        return;
      }
      setIsEditingSettings(false);
      setEditedConfig(null);
      if (superseded) {
        refreshConfig();
        return;
      }
      const saved = resp.result as HdmiSwitchConfig | undefined;
      if (saved) setConfig(saved);
    }).then(sent => {
      // No callback runs when the channel is closed; do not leave the form
      // stuck in a saving state.
      if (!sent && seq === saveSeq.current) {
        configEventDuringSave.current = false;
        settleSave();
      }
    });
  };

  const activeLabel =
    hdmiSwitchState && hdmiSwitchState.activeInput >= 0 && config
      ? config.labels[hdmiSwitchState.activeInput] || `PC${hdmiSwitchState.activeInput + 1}`
      : null;

  return (
    <div className="space-y-4">
      <SettingsPageHeader title={m.hdmi_switch()} description={m.hdmi_switch_description()} />

      {hdmiSwitchState === null || config === null ? (
        <Card className="flex min-h-[120px] items-center justify-center p-3">
          <LoadingSpinner className="h-6 w-6 text-blue-500 dark:text-blue-400" />
        </Card>
      ) : (
        <Card className="min-h-[120px] animate-fadeIn opacity-0">
          <div className="space-y-4 p-3">
            {/* Status */}
            <div className="flex items-center justify-between">
              <div className="flex items-center space-x-2">
                <span className="text-sm text-slate-600 dark:text-slate-400">
                  <LuHdmiPort
                    strokeWidth={3}
                    className={`mr-1 inline ${hdmiSwitchState.online ? "text-green-600" : "text-slate-300"}`}
                  />
                  {m.hdmi_switch_active_input()}
                </span>
              </div>
              <span className="text-sm font-semibold text-slate-900 dark:text-slate-100">
                {!hdmiSwitchState.online
                  ? config.host
                    ? m.hdmi_switch_offline()
                    : m.hdmi_switch_not_configured()
                  : activeLabel || m.hdmi_switch_unknown_input()}
              </span>
            </div>

            {isEditingSettings && editedConfig ? (
              /* Settings form */
              <div className="space-y-3">
                <InputFieldWithLabel
                  id="hdmi-switch-host"
                  size="SM"
                  label={m.hdmi_switch_host()}
                  placeholder="192.168.1.10"
                  value={editedConfig.host}
                  onChange={e => setEditedConfig({ ...editedConfig, host: e.target.value.trim() })}
                />
                <div className="grid grid-cols-2 gap-2">
                  <InputFieldWithLabel
                    id="hdmi-switch-tcp-port"
                    size="SM"
                    label={m.hdmi_switch_tcp_port()}
                    type="number"
                    min={1}
                    max={65535}
                    value={editedConfig.port}
                    onChange={e =>
                      setEditedConfig({ ...editedConfig, port: Number(e.target.value) })
                    }
                  />
                  <InputFieldWithLabel
                    id="hdmi-switch-port-count"
                    size="SM"
                    label={m.hdmi_switch_port_count()}
                    type="number"
                    min={1}
                    max={16}
                    value={portCountDraft}
                    onChange={e => setPortCountDraft(e.target.value.replace(/[^0-9]/g, ""))}
                    onBlur={() => setPortCountDraft(String(clampPortCount(portCountDraft)))}
                  />
                </div>
                <div>
                  <p className="mb-2 text-[13px] font-medium text-slate-900 dark:text-slate-100">
                    {m.hdmi_switch_port_labels()}
                  </p>
                  <div className="grid grid-cols-2 gap-2">
                    {Array.from({ length: clampPortCount(portCountDraft) }, (_, i) => (
                      <InputFieldWithLabel
                        key={i}
                        id={`hdmi-switch-port-label-${i}`}
                        size="XS"
                        label={`PC${i + 1}`}
                        value={editedConfig.labels[i] ?? ""}
                        maxLength={24}
                        onChange={e => {
                          const labels = [...editedConfig.labels];
                          while (labels.length <= i) {
                            labels.push("");
                          }
                          labels[i] = e.target.value;
                          setEditedConfig({ ...editedConfig, labels });
                        }}
                      />
                    ))}
                  </div>
                </div>
                <div className="flex items-center justify-end space-x-2">
                  <Button
                    size="SM"
                    theme="light"
                    text={m.cancel()}
                    onClick={() => {
                      setIsEditingSettings(false);
                      setEditedConfig(null);
                    }}
                  />
                  <Button
                    size="SM"
                    theme="primary"
                    text={m.hdmi_switch_save_settings()}
                    disabled={isSaving || isReconciling}
                    onClick={handleSaveSettings}
                  />
                </div>
              </div>
            ) : (
              <>
                {/* Port selection grid */}
                <div className="grid grid-cols-2 gap-2">
                  {config.labels.map((label, i) => {
                    const isActive = hdmiSwitchState.activeInput === i;
                    const isPending = pendingInput === i;
                    return (
                      <Button
                        key={i}
                        size="SM"
                        theme={isActive ? "primary" : "light"}
                        text={label || `PC${i + 1}`}
                        loading={isPending}
                        disabled={pendingInput !== null || !hdmiSwitchState.online}
                        onClick={() => handleSwitchInput(i)}
                      />
                    );
                  })}
                </div>

                <hr className="border-slate-700/30 dark:border-slate-600/30" />

                {/* Settings entry */}
                <div className="flex items-center justify-between">
                  <p className="text-xs text-slate-500 dark:text-slate-400">
                    {config.host
                      ? `${config.host}:${config.port} · ${m.hdmi_switch_port_count()}: ${config.port_count}`
                      : m.hdmi_switch_not_configured()}
                  </p>
                  <Button
                    size="XS"
                    theme="light"
                    LeadingIcon={LuSettings2}
                    text={m.hdmi_switch_settings()}
                    disabled={isReconciling}
                    onClick={handleEditSettings}
                  />
                </div>
              </>
            )}
          </div>
        </Card>
      )}
    </div>
  );
}
