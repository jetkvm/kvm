import { useCallback, useEffect, useRef, useState } from "react";
import { FieldErrors, FieldValues, FormProvider, useController, useForm } from "react-hook-form";
import { PlugsConnectedIcon } from "@phosphor-icons/react/PlugsConnected";
import dayjs from "dayjs";
import relativeTime from "dayjs/plugin/relativeTime";
import validator from "validator";

import WifiNetworksCard from "@components/WifiNetworksCard";
import PublicIPCard from "@components/PublicIPCard";
import {
  NetworkSettings,
  NetworkState,
  RFC3339Time,
  useCapability,
  useNetworkStateStore,
  useRTCStore,
} from "@hooks/stores";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { useTailscaleStatus } from "@hooks/useTailscaleStatus";
import { Button } from "@components/Button";
import { ConfirmDialog } from "@components/ConfirmDialog";
import CustomTimeSyncCard from "@components/CustomTimeSyncCard";
import DhcpLeaseCard from "@components/DhcpLeaseCard";
import EmptyCard from "@components/EmptyCard";
import InputField from "@components/InputField";
import Ipv6NetworkCard from "@components/Ipv6NetworkCard";
import { Select, type SelectOption } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@/components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import { type NetworkChange, NetworkChanges } from "@components/NetworkChanges";
import { SettingsPanels, useSelectSettingsPanel } from "@components/SettingsPanels";
import StaticIpv4Card from "@components/StaticIpv4Card";
import StaticIpv6Card from "@components/StaticIpv6Card";
import { CopyField } from "@components/CopyField";
import { netMaskFromCidr4 } from "@/utils/ip";
import { getNetworkSettings, getNetworkState } from "@/utils/jsonrpc";
import notifications from "@/notifications";
import { m } from "@localizations/messages";

dayjs.extend(relativeTime);

const isLLDPAvailable = false; // LLDP is not supported yet

const resolveOnRtcReady = () => {
  return new Promise(resolve => {
    // Check if RTC is already connected
    const currentState = useRTCStore.getState();
    if (currentState.rpcDataChannel?.readyState === "open") {
      // Already connected, fetch data immediately
      return resolve(void 0);
    }

    // Not connected yet, subscribe to state changes
    const unsubscribe = useRTCStore.subscribe(state => {
      if (state.rpcDataChannel?.readyState === "open") {
        unsubscribe(); // Clean up subscription
        return resolve(void 0);
      }
    });
  });
};

export function LifeTimeLabel({ lifetime }: Readonly<{ lifetime: RFC3339Time }>) {
  const [remaining, setRemaining] = useState<string | null>(null);

  // rrecalculate remaining time every 30 seconds
  useEffect(() => {
    setRemaining(dayjs(lifetime).fromNow());

    const interval = setInterval(() => {
      setRemaining(dayjs(lifetime).fromNow());
    }, 1000 * 30);
    return () => clearInterval(interval);
  }, [lifetime]);

  return (
    <>
      <span className="text-sm font-medium">{remaining && <> {remaining}</>}</span>
      <span className="text-xs font-normal text-ink-subtle">
        &nbsp;({dayjs(lifetime).format("YYYY-MM-DD HH:mm")})
      </span>
    </>
  );
}

const NonCustomDomainOptions = ["dhcp", "local"];
const DhcpClientOptions = ["jetdhcpc", "udhcpc"];

type SelectField =
  | "domain"
  | "mdns_mode"
  | "ipv4_mode"
  | "dhcp_client"
  | "ipv6_mode"
  | "time_sync_mode"
  | "lldp_mode";

function FormSelect({
  name,
  options,
  error,
}: {
  name: SelectField;
  options: SelectOption[];
  error?: string;
}) {
  const { field } = useController<NetworkSettings, SelectField>({ name });
  return (
    <Select
      size="SM"
      name={name}
      value={field.value ?? ""}
      onChange={field.onChange}
      options={options}
      error={error}
    />
  );
}

export default function SettingsNetworkRoute() {
  const { send } = useJsonRpc();
  const { status: tailscaleStatus } = useTailscaleStatus();

  const networkState = useNetworkStateStore(state => state);
  // A device hides the settings it cannot change by not reporting them.
  const hasHttpProxy = useCapability("http_proxy");
  const hasDomain = useCapability("domain");
  const hasMdns = useCapability("mdns");
  const hasIpv6 = useCapability("ipv6");
  const hasWifi = useCapability("wifi");
  const setNetworkState = useNetworkStateStore(state => state.setNetworkState);

  // Some input needs direct state management. Mostly options that open more details
  const [customDomain, setCustomDomain] = useState<string>("");

  // Confirm dialog
  const [isCloudAdopted, setIsCloudAdopted] = useState(false);
  const [showRenewLeaseConfirm, setShowRenewLeaseConfirm] = useState(false);

  // We use this to determine whether the settings have changed
  const initialSettingsRef = useRef<NetworkSettings | null>(null);

  const [showCriticalSettingsConfirm, setShowCriticalSettingsConfirm] = useState(false);
  const [stagedSettings, setStagedSettings] = useState<NetworkSettings | null>(null);
  const [criticalChanges, setCriticalChanges] = useState<NetworkChange[]>([]);

  const fetchNetworkData = useCallback(async () => {
    try {
      console.log("Fetching network data...");

      const [settings, state] = (await Promise.all([getNetworkSettings(), getNetworkState()])) as [
        NetworkSettings,
        NetworkState,
      ];

      setNetworkState(state);

      const settingsWithDefaults = {
        ...settings,

        domain: settings.domain || "local", // TODO: null means local domain TRUE?????
        mdns_mode: settings.mdns_mode || "disabled",
        time_sync_mode: settings.time_sync_mode || "ntp_only",
        ipv4_static: {
          address: settings.ipv4_static?.address || state.dhcp_lease?.ip || "",
          netmask: settings.ipv4_static?.netmask || state.dhcp_lease?.netmask || "",
          gateway: settings.ipv4_static?.gateway || state.dhcp_lease?.routers?.[0] || "",
          dns: settings.ipv4_static?.dns || state.dhcp_lease?.dns_servers || [],
        },
        ipv6_static: {
          prefix: settings.ipv6_static?.prefix || state.ipv6_addresses?.[0]?.prefix || "",
          gateway: settings.ipv6_static?.gateway || "",
          dns: settings.ipv6_static?.dns || [],
        },
      };

      if (!NonCustomDomainOptions.includes(settingsWithDefaults.domain)) {
        setCustomDomain(settingsWithDefaults.domain);
        settingsWithDefaults.domain = "custom";
      }

      initialSettingsRef.current = settingsWithDefaults;
      return { settings: settingsWithDefaults, state };
    } catch (err) {
      notifications.error(
        m.network_settings_load_error({
          error: err instanceof Error ? err.message : m.unknown_error(),
        }),
      );
      throw err;
    }
  }, [setNetworkState, setCustomDomain]);

  useEffect(() => {
    send("getCloudState", {}, (resp: JsonRpcResponse) => {
      if ("result" in resp) {
        const state = resp.result as { connected: boolean };
        setIsCloudAdopted(state.connected);
      }
    });
  }, [send]);

  const formMethods = useForm<NetworkSettings>({
    mode: "onBlur",

    defaultValues: async () => {
      // Ensure data channel is ready, before fetching network data from the device
      await resolveOnRtcReady();
      const { settings } = await fetchNetworkData();
      return settings;
    },
  });

  const prepareSettings = useCallback(
    (data: FieldValues) => {
      return {
        ...data,

        // If custom domain option is selected, use the custom domain as value
        domain: data.domain === "custom" ? customDomain : data.domain,
      } as NetworkSettings;
    },
    [customDomain],
  );

  const { register, handleSubmit, watch, formState, reset, getValues, setValue } = formMethods;
  const reloadSettings = useCallback(
    () =>
      fetchNetworkData().then(
        ({ settings }) => {
          // IPv4 belongs to the network just joined; other unsaved edits, such as
          // the hostname, are device-wide and stay unsaved.
          const edited = getValues();
          const kept = (Object.keys(formState.dirtyFields) as (keyof NetworkSettings)[]).filter(
            key => !key.startsWith("ipv4"),
          );
          reset(settings);
          for (const key of kept) setValue(key, edited[key], { shouldDirty: true });
        },
        () => undefined,
      ),
    [fetchNetworkData, formState, getValues, reset, setValue],
  );

  const onSubmit = useCallback(
    async (settings: NetworkSettings) => {
      if (settings.ipv4_static?.address?.includes("/")) {
        const parts = settings.ipv4_static.address.split("/");
        const cidrNotation = Number.parseInt(parts[1]);
        if (Number.isNaN(cidrNotation) || cidrNotation < 0 || cidrNotation > 32) {
          return notifications.error(m.network_ipv4_invalid_cidr());
        }
        settings.ipv4_static.netmask = netMaskFromCidr4(cidrNotation);
        settings.ipv4_static.address = parts[0];
      }

      if (settings.ipv4_static) {
        settings.ipv4_static.dns = settings.ipv4_static.dns.filter(Boolean);
      }

      send("setNetworkSettings", { settings }, async resp => {
        if ("error" in resp) {
          notifications.error(
            m.network_save_settings_failed({
              error: resp.error.message || m.unknown_error(),
            }),
          );
        } else {
          // If the settings are saved successfully, fetch the latest network data and reset the form
          // We do this so we get all the form state values, for stuff like is the form dirty, etc...

          try {
            const networkData = await fetchNetworkData();
            if (!networkData) return;

            reset(networkData.settings);
            notifications.success(m.network_save_settings_success());
          } catch (error) {
            console.error("Failed to fetch network data:", error);
          }
          notifications.success(m.network_dhcp_lease_renew_success());
        }
      });
    },
    [fetchNetworkData, reset, send],
  );

  const onSubmitGate = useCallback(
    async (data: FieldValues) => {
      const settings = prepareSettings(data);
      const dirty = formState.dirtyFields;

      // Build list of critical changes for display
      const changes: NetworkChange[] = [];

      if (dirty.dhcp_client) {
        changes.push({
          label: m.network_dhcp_client_title(),
          from: initialSettingsRef.current?.dhcp_client as string,
          to: data.dhcp_client as string,
        });
      }

      if (dirty.ipv4_mode) {
        changes.push({
          label: m.network_ipv4_mode_title(),
          from: initialSettingsRef.current?.ipv4_mode as string,
          to: data.ipv4_mode as string,
        });
      }

      if (dirty.ipv4_static?.address) {
        changes.push({
          label: m.network_ipv4_address(),
          from: initialSettingsRef.current?.ipv4_static?.address as string,
          to: data.ipv4_static?.address as string,
        });
      }

      if (dirty.ipv4_static?.netmask) {
        changes.push({
          label: m.network_ipv4_netmask(),
          from: initialSettingsRef.current?.ipv4_static?.netmask as string,
          to: data.ipv4_static?.netmask as string,
        });
      }

      if (dirty.ipv4_static?.gateway) {
        changes.push({
          label: m.network_ipv4_gateway(),
          from: initialSettingsRef.current?.ipv4_static?.gateway as string,
          to: data.ipv4_static?.gateway as string,
        });
      }

      if (
        dirty.ipv4_static?.dns &&
        dirty.ipv4_static.dns.length > 0 &&
        dirty.ipv4_static.dns.every(dirty => dirty)
      ) {
        changes.push({
          label: m.network_ipv4_dns(),
          from: initialSettingsRef.current?.ipv4_static?.dns.join(", ").toString() ?? "",
          to: data.ipv4_static?.dns.join(", ").toString() ?? "",
        });
      }

      if (dirty.ipv6_mode) {
        changes.push({
          label: m.network_ipv6_mode_title(),
          from: initialSettingsRef.current?.ipv6_mode as string,
          to: data.ipv6_mode as string,
        });
      }

      if (dirty.ipv6_static?.prefix) {
        changes.push({
          label: m.network_ipv6_prefix(),
          from: initialSettingsRef.current?.ipv6_static?.prefix as string,
          to: data.ipv6_static?.prefix as string,
        });
      }

      if (dirty.ipv6_static?.gateway) {
        changes.push({
          label: m.network_ipv6_gateway(),
          from: initialSettingsRef.current?.ipv6_static?.gateway as string,
          to: data.ipv6_static?.gateway as string,
        });
      }

      if (
        dirty.ipv6_static?.dns &&
        dirty.ipv6_static.dns.length > 0 &&
        dirty.ipv6_static.dns.every(dirty => dirty)
      ) {
        changes.push({
          label: m.network_ipv6_dns(),
          from: initialSettingsRef.current?.ipv6_static?.dns.join(", ").toString() ?? "",
          to: data.ipv6_static?.dns.join(", ").toString() ?? "",
        });
      }

      // If no critical fields are changed, save immediately
      if (changes.length === 0) return onSubmit(settings);

      // Show confirmation dialog for critical changes
      setStagedSettings(settings);
      setCriticalChanges(changes);
      setShowCriticalSettingsConfirm(true);
    },
    [prepareSettings, formState.dirtyFields, onSubmit],
  );

  const dhcpClient = watch("dhcp_client");
  const ipv4mode = watch("ipv4_mode");
  const ipv6mode = watch("ipv6_mode");
  const ipv6CardHidden =
    ipv6mode === "disabled" ||
    (ipv6mode !== "static" &&
      !networkState?.ipv6_link_local &&
      !networkState?.ipv6_addresses?.length);
  const domain = watch("domain");
  const timeSyncMode = watch("time_sync_mode");

  const onDhcpLeaseRenew = () => {
    send("renewDHCPLease", {}, resp => {
      if ("error" in resp) {
        notifications.error(
          m.network_dhcp_lease_renew_failed({
            error: resp.error.message || m.unknown_error(),
          }),
        );
      } else {
        notifications.success(m.network_dhcp_lease_renew_success());
      }
    });
  };

  const selectPanel = useSelectSettingsPanel();
  const showFirstError = (errors: FieldErrors<NetworkSettings>) => {
    const field = Object.keys(errors)[0] ?? "";
    if (field.startsWith("ipv4") || field === "dhcp_client") selectPanel("ipv4");
    else if (field.startsWith("ipv6")) selectPanel("ipv6");
    else if (field.startsWith("time_sync") || field === "http_proxy") selectPanel("time");
    else selectPanel(null);
  };

  const saveButton = (
    <Button
      size="SM"
      theme="primary"
      disabled={!(formState.isDirty || formState.isSubmitting)}
      loading={formState.isSubmitting}
      type="submit"
      text={m.network_save_settings()}
    />
  );

  return (
    <>
      <FormProvider {...formMethods}>
        {/* This is a bug in react. The fix hasn'e been released yet. https://github.com/facebook/react/pull/35062 */}
        {}
        <form onSubmit={handleSubmit(onSubmitGate, showFirstError)} className="space-y-6">
          <SettingsPageHeader
            title={m.network_title()}
            description={m.network_description()}
            action={saveButton}
          />

          <SettingsPanels
            panels={[
              {
                id: "general",
                label: m.network_tab_general(),
                content: (
                  <>
                    {hasWifi && <WifiNetworksCard onSwitched={reloadSettings} />}

                    <SettingsSection>
                      <SettingsItem
                        title={m.network_mac_address_title()}
                        description={m.network_mac_address_description()}
                        action={<CopyField value={networkState?.mac_address ?? ""} />}
                      />

                      <SettingsItem
                        title={m.network_hostname_title()}
                        description={m.network_hostname_description()}
                      >
                        <div className="w-56 max-w-full">
                          <InputField
                            size="SM"
                            placeholder={networkState?.hostname || "jetkvm"}
                            {...register("hostname")}
                            error={formState.errors.hostname?.message}
                          />
                          {formState.dirtyFields.hostname &&
                            tailscaleStatus?.builtin &&
                            tailscaleStatus.backendState === "Running" && (
                              <p className="mt-[6px] text-[13px] leading-normal text-ink-muted">
                                {m.network_hostname_tailscale_hint()}
                              </p>
                            )}
                        </div>
                      </SettingsItem>

                      {hasDomain && (
                        <SettingsItem
                          title={m.network_domain_title()}
                          description={m.network_domain_description()}
                        >
                          <FormSelect
                            name="domain"
                            options={[
                              {
                                value: "dhcp",
                                label: m.network_domain_dhcp_provided(),
                              },
                              { value: "local", label: m.network_domain_local() },
                              { value: "custom", label: m.network_domain_custom() },
                            ]}
                            error={formState.errors.domain?.message}
                          />
                        </SettingsItem>
                      )}

                      {hasDomain && domain === "custom" && (
                        <SettingsItem title={m.network_custom_domain()}>
                          <div className="w-56 max-w-full">
                            <InputField
                              size="SM"
                              type="text"
                              placeholder="home.example.com"
                              value={customDomain}
                              onChange={e => {
                                setCustomDomain(e.target.value);
                              }}
                            />
                          </div>
                        </SettingsItem>
                      )}

                      {hasMdns && (
                        <SettingsItem
                          title={m.network_mdns_title()}
                          description={m.network_mdns_description()}
                        >
                          <FormSelect
                            name="mdns_mode"
                            options={[
                              { value: "disabled", label: m.network_mdns_disabled() },
                              { value: "auto", label: m.network_mdns_auto() },
                              { value: "ipv4_only", label: m.network_mdns_ipv4_only() },
                              { value: "ipv6_only", label: m.network_mdns_ipv6_only() },
                            ]}
                          />
                        </SettingsItem>
                      )}
                    </SettingsSection>
                  </>
                ),
              },
              {
                id: "ipv4",
                label: m.network_ipv4_mode_title(),
                content: (
                  <>
                    <SettingsSection>
                      <SettingsItem title={m.network_ipv4_mode_title()}>
                        <FormSelect
                          name="ipv4_mode"
                          options={[
                            { value: "dhcp", label: m.network_ipv4_mode_dhcp() },
                            { value: "static", label: m.network_ipv4_mode_static() },
                          ]}
                        />
                      </SettingsItem>

                      <SettingsItem title={m.network_dhcp_client_title()}>
                        {dhcpClient && !DhcpClientOptions.includes(dhcpClient) ? (
                          <span className="font-mono text-[13px] text-ink">{dhcpClient}</span>
                        ) : (
                          <FormSelect
                            name="dhcp_client"
                            options={[
                              {
                                value: "jetdhcpc",
                                label: m.network_dhcp_client_jetkvm(),
                              },
                              { value: "udhcpc", label: "udhcpc" },
                            ]}
                          />
                        )}
                      </SettingsItem>
                    </SettingsSection>

                    {formState.isLoading ? (
                      <SettingsSection>
                        <div className="animate-pulse space-y-2">
                          <div className="h-4 w-1/4 rounded bg-surface-strong" />
                          <div className="h-4 w-1/2 rounded bg-surface-strong" />
                          <div className="h-4 w-1/3 rounded bg-surface-strong" />
                        </div>
                      </SettingsSection>
                    ) : ipv4mode === "static" ? (
                      <StaticIpv4Card />
                    ) : ipv4mode === "dhcp" && !!formState.dirtyFields.ipv4_mode ? (
                      <EmptyCard
                        IconElm={PlugsConnectedIcon}
                        headline={m.network_pending_dhcp_mode_change_headline()}
                        description={m.network_pending_dhcp_mode_change_description()}
                      />
                    ) : ipv4mode === "dhcp" ? (
                      <DhcpLeaseCard
                        networkState={networkState}
                        setShowRenewLeaseConfirm={setShowRenewLeaseConfirm}
                      />
                    ) : (
                      <EmptyCard
                        IconElm={PlugsConnectedIcon}
                        headline={m.network_no_information_headline()}
                        description={m.network_no_information_description()}
                      />
                    )}

                    {isCloudAdopted && <PublicIPCard />}
                  </>
                ),
              },
              ...(hasIpv6
                ? [
                    {
                      id: "ipv6",
                      label: m.network_ipv6_mode_title(),
                      content: (
                        <>
                          <SettingsSection>
                            <SettingsItem title={m.network_ipv6_mode_title()}>
                              <FormSelect
                                name="ipv6_mode"
                                options={[
                                  {
                                    value: "disabled",
                                    label: m.network_ipv6_mode_disabled(),
                                  },
                                  { value: "slaac", label: m.network_ipv6_mode_slaac() },
                                  {
                                    value: "static",
                                    label: m.network_ipv6_mode_static(),
                                  },
                                  {
                                    value: "link_local",
                                    label: m.network_ipv6_mode_link_local(),
                                  },
                                ]}
                              />
                            </SettingsItem>
                          </SettingsSection>

                          {ipv6CardHidden ? null : !networkState ? (
                            <SettingsSection title={m.network_ipv6_information()}>
                              <div className="animate-pulse space-y-2">
                                <div className="h-4 w-1/3 rounded bg-surface-strong" />
                                <div className="h-4 w-1/2 rounded bg-surface-strong" />
                                <div className="h-4 w-1/3 rounded bg-surface-strong" />
                              </div>
                            </SettingsSection>
                          ) : ipv6mode === "static" ? (
                            <StaticIpv6Card />
                          ) : (
                            <Ipv6NetworkCard networkState={networkState || undefined} />
                          )}
                        </>
                      ),
                    },
                  ]
                : []),
              {
                id: "time",
                label: hasHttpProxy ? m.network_tab_time_proxy() : m.network_time_sync_title(),
                content: (
                  <>
                    <SettingsSection>
                      <SettingsItem
                        title={m.network_time_sync_title()}
                        description={m.network_time_sync_description()}
                      >
                        <FormSelect
                          name="time_sync_mode"
                          options={[
                            {
                              value: "ntp_only",
                              label: m.network_time_sync_ntp_only(),
                            },
                            {
                              value: "ntp_and_http",
                              label: m.network_time_sync_ntp_and_http(),
                            },
                            {
                              value: "http_only",
                              label: m.network_time_sync_http_only(),
                            },
                            { value: "custom", label: m.network_time_sync_custom() },
                          ]}
                        />
                      </SettingsItem>

                      {hasHttpProxy && (
                        <SettingsItem
                          title={m.network_http_proxy_title()}
                          description={m.network_http_proxy_description()}
                        >
                          <div className="w-64 max-w-full">
                            <InputField
                              size="SM"
                              placeholder="http://proxy.example.com:8080"
                              {...register("http_proxy", {
                                validate: (value: string | null) => {
                                  if (value === "" || value === null) return true;
                                  if (
                                    !validator.isURL(value || "", {
                                      protocols: ["http", "https"],
                                    })
                                  ) {
                                    return m.network_http_proxy_invalid();
                                  }
                                  return true;
                                },
                              })}
                              error={formState.errors.http_proxy?.message}
                            />
                          </div>
                        </SettingsItem>
                      )}

                      {isLLDPAvailable && (
                        <SettingsItem
                          title={m.network_ll_dp_title()}
                          description={m.network_ll_dp_description()}
                        >
                          <FormSelect
                            name="lldp_mode"
                            options={[
                              {
                                value: "disabled",
                                label: m.network_ll_dp_disabled(),
                              },
                              { value: "basic", label: m.network_ll_dp_basic() },
                              { value: "all", label: m.network_ll_dp_all() },
                            ]}
                          />
                        </SettingsItem>
                      )}
                    </SettingsSection>

                    {timeSyncMode === "custom" && <CustomTimeSyncCard />}
                  </>
                ),
              },
            ]}
          />
        </form>
      </FormProvider>

      {/* Critical change confirm */}
      <ConfirmDialog
        open={showCriticalSettingsConfirm}
        title={m.network_save_settings_apply_title()}
        variant="warning"
        confirmText={m.network_save_settings_confirm()}
        onConfirm={() => {
          setShowCriticalSettingsConfirm(false);
          if (stagedSettings) onSubmit(stagedSettings);

          // Wait for the close animation to finish before resetting the staged settings
          setTimeout(() => {
            setStagedSettings(null);
            setCriticalChanges([]);
          }, 500);
        }}
        onClose={() => {
          setShowCriticalSettingsConfirm(false);
        }}
        isConfirming={formState.isSubmitting}
        description={m.network_save_settings_confirm_description()}
      >
        <NetworkChanges changes={criticalChanges} />
      </ConfirmDialog>

      <ConfirmDialog
        open={showRenewLeaseConfirm}
        title={m.dhcp_lease_renew()}
        variant="warning"
        confirmText={m.network_dhcp_lease_renew_confirm()}
        description={
          <>
            <p>{m.network_dhcp_lease_renew_confirm_description()}</p>
            <p>
              {m.network_dhcp_lease_renew_confirm_new_a()}{" "}
              <strong>{m.network_dhcp_lease_renew_confirm_new_b()}</strong>.
            </p>
          </>
        }
        onConfirm={() => {
          setShowRenewLeaseConfirm(false);
          onDhcpLeaseRenew();
        }}
        onClose={() => setShowRenewLeaseConfirm(false)}
      />
    </>
  );
}
