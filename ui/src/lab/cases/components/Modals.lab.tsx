import type { ReactNode } from "react";

import { ConfirmDialogPanel, DialogList } from "@components/ConfirmDialog";
import { NetworkChanges } from "@components/NetworkChanges";
import { TailnetNameScope } from "@components/TailscaleHttps";
import TextArea from "@components/TextArea";
import { m } from "@localizations/messages.js";

import { Case } from "../../Case";

const grid = "grid w-full items-start gap-5 md:grid-cols-2 2xl:grid-cols-3";
const noop = () => undefined;

function Shot({ where, note, children }: { where: string; note?: string; children: ReactNode }) {
  return (
    <figure className="space-y-2">
      <figcaption className="text-xs text-slate-600 dark:text-slate-400">
        <span className="font-medium text-slate-900 dark:text-white">{where}</span>
        {note && ` · ${note}`}
      </figcaption>
      <div className="overflow-hidden rounded-xl bg-slate-950/35 px-4 py-6 dark:bg-black/60">
        {children}
      </div>
    </figure>
  );
}

export default function ModalsLab() {
  return (
    <>
      <Case title="Network" className={grid}>
        <Shot where="Network → IPv4 → Renew lease">
          <ConfirmDialogPanel
            variant="warning"
            title={m.dhcp_lease_renew()}
            description={
              <>
                <p>{m.network_dhcp_lease_renew_confirm_description()}</p>
                <p>
                  {m.network_dhcp_lease_renew_confirm_new_a()}{" "}
                  <strong>{m.network_dhcp_lease_renew_confirm_new_b()}</strong>.
                </p>
              </>
            }
            confirmText={m.network_dhcp_lease_renew_confirm()}
            onConfirm={noop}
          />
        </Shot>
        <Shot where="Network → Save" note="when a change can drop the connection">
          <ConfirmDialogPanel
            variant="warning"
            title={m.network_save_settings_apply_title()}
            description={m.network_save_settings_confirm_description()}
            confirmText={m.network_save_settings_confirm()}
            onConfirm={noop}
          >
            <NetworkChanges
              changes={[
                { label: "IPv4", from: "DHCP", to: "Static" },
                { label: "IPv4 address", from: "192.168.1.50", to: "192.168.1.60" },
                { label: "Hostname", from: "", to: "workshop-kvm" },
              ]}
            />
          </ConfirmDialogPanel>
        </Shot>
      </Case>

      <Case title="This JetKVM and Developer" className={grid}>
        <Shot where="This JetKVM → Factory reset">
          <ConfirmDialogPanel
            variant="danger"
            title={m.advanced_factory_reset_dialog_title()}
            description={m.advanced_factory_reset_dialog_lead()}
            confirmText={m.advanced_factory_reset_confirm()}
            onConfirm={noop}
          >
            <DialogList
              title={m.advanced_factory_reset_erased()}
              items={[
                m.advanced_factory_reset_item_settings(),
                m.advanced_factory_reset_item_images(),
                m.advanced_factory_reset_item_tls(),
                m.advanced_factory_reset_item_ssh(),
              ]}
            />
          </ConfirmDialogPanel>
        </Shot>
        <Shot where="This JetKVM → Factory reset" note="a JetKVM with a TF card slot">
          <ConfirmDialogPanel
            variant="danger"
            title={m.advanced_factory_reset_dialog_title()}
            description={m.advanced_factory_reset_dialog_lead_removable_storage()}
            confirmText={m.advanced_factory_reset_confirm_removable_storage()}
            onConfirm={noop}
          >
            <DialogList
              title={m.advanced_factory_reset_erased()}
              items={[
                m.advanced_factory_reset_item_settings(),
                m.advanced_factory_reset_item_wifi(),
                m.advanced_factory_reset_item_passwords(),
                m.advanced_factory_reset_item_cloud(),
                m.advanced_factory_reset_item_tls(),
              ]}
            />
            <DialogList
              title={m.advanced_factory_reset_kept()}
              items={[m.advanced_factory_reset_item_tf_files()]}
            />
          </ConfirmDialogPanel>
        </Shot>
        <Shot where="This JetKVM → Reboot">
          <ConfirmDialogPanel
            title={m.general_reboot_dialog_title()}
            description={m.general_reboot_description()}
            confirmText={m.general_reboot_yes_button()}
            onConfirm={noop}
          />
        </Shot>
        <Shot where="This JetKVM → Reboot" note="pending">
          <ConfirmDialogPanel
            title={m.general_reboot_dialog_title()}
            description={m.general_reboot_description()}
            confirmText={m.general_reboot_yes_button()}
            onConfirm={noop}
            isConfirming
          />
        </Shot>
        <Shot where="Developer → Loopback only">
          <ConfirmDialogPanel
            variant="warning"
            title={m.advanced_loopback_warning_title()}
            description={m.advanced_loopback_warning_description()}
            confirmText={m.advanced_loopback_warning_confirm()}
            onConfirm={noop}
          >
            <DialogList
              title={m.advanced_loopback_warning_before()}
              items={[m.advanced_loopback_warning_ssh(), m.advanced_loopback_warning_cloud()]}
            />
          </ConfirmDialogPanel>
        </Shot>
      </Case>

      <Case title="Macros" className={grid}>
        <Shot where="Macros → Delete" note="from the list">
          <ConfirmDialogPanel
            variant="danger"
            title={m.macros_confirm_delete_title()}
            description={m.macros_confirm_delete_description({ name: "Lock screen" })}
            confirmText={m.delete()}
            onConfirm={noop}
          />
        </Shot>
        <Shot where="Macros → Edit → Delete">
          <ConfirmDialogPanel
            variant="danger"
            title={m.macros_delete_macro()}
            description={m.macros_delete_confirm()}
            confirmText={m.delete()}
            onConfirm={noop}
          />
        </Shot>
        <Shot where="Macros → Delete" note="while it deletes">
          <ConfirmDialogPanel
            variant="danger"
            title={m.macros_confirm_delete_title()}
            description={m.macros_confirm_delete_description({ name: "Lock screen" })}
            confirmText={m.delete()}
            onConfirm={noop}
            isConfirming
          />
        </Shot>
      </Case>

      <Case title="Access" className={grid}>
        <Shot where="Tailscale → Switch to the built-in client">
          <ConfirmDialogPanel
            variant="warning"
            title={m.tailscale_switch_builtin_title()}
            description={m.tailscale_switch_builtin_description()}
            confirmText={m.tailscale_switch_builtin_confirm()}
            onConfirm={noop}
          >
            <DialogList
              title={m.tailscale_switch_builtin_not_kept()}
              items={[
                m.tailscale_switch_builtin_not_kept_ssh(),
                m.tailscale_switch_builtin_not_kept_routes(),
                m.tailscale_switch_builtin_not_kept_hostname(),
              ]}
            />
          </ConfirmDialogPanel>
        </Shot>
        <Shot where="Password and HTTPS → HTTPS → Tailscale">
          <ConfirmDialogPanel
            title={m.access_tls_tailscale_dialog_title()}
            description={m.access_tls_tailscale_dialog_description()}
            confirmText={m.access_tls_tailscale_turn_on()}
            onConfirm={noop}
            wide
          >
            <TailnetNameScope name="jetkvm-0a1b2c3d4e5f6071-3.quiet-harbor.ts.net" />
          </ConfirmDialogPanel>
        </Shot>
        <Shot where="Agents and API → Revoke">
          <ConfirmDialogPanel
            variant="danger"
            title="Revoke Build server?"
            description="The token stops working at once. You cannot restore a revoked token."
            confirmText="Revoke"
            onConfirm={noop}
          />
        </Shot>
      </Case>

      <Case title="Wi-Fi" className={grid}>
        <Shot where="Network → Wi-Fi → Connect">
          <ConfirmDialogPanel
            title={m.wifi_networks_connect_title({ ssid: "Workshop" })}
            description={m.wifi_networks_connect_lead({ ssid: "Workshop", current: "Office" })}
            confirmText={m.wifi_networks_connect()}
            onConfirm={noop}
          >
            <DialogList
              items={[
                {
                  when: m.wifi_networks_if_unreachable({ ssid: "Workshop" }),
                  then: m.wifi_networks_page_disconnects(),
                },
                {
                  when: m.wifi_networks_if_cannot_join({ ssid: "Workshop" }),
                  then: m.wifi_networks_returns_to_saved(),
                },
              ]}
            />
          </ConfirmDialogPanel>
        </Shot>
        <Shot where="Network → Wi-Fi → Remove">
          <ConfirmDialogPanel
            variant="danger"
            title={m.wifi_networks_remove_title({ ssid: "Workshop" })}
            description={m.wifi_networks_remove_current_lead({ ssid: "Workshop" })}
            confirmText={m.wifi_networks_remove()}
            onConfirm={noop}
          >
            <DialogList
              items={[
                {
                  when: m.wifi_networks_if_unreachable_other(),
                  then: m.wifi_networks_page_disconnects(),
                },
              ]}
            />
          </ConfirmDialogPanel>
        </Shot>
        <Shot where="Network → Wi-Fi → Add network" note="the form is not shown here">
          <ConfirmDialogPanel
            title={m.wifi_networks_add_title()}
            description={m.wifi_networks_add_description()}
            confirmText={m.wifi_networks_save()}
            onConfirm={noop}
          />
        </Shot>
      </Case>

      <Case title="Copy text from the screen" className={grid}>
        <Shot where="Action bar → Copy text" note="while it reads">
          <ConfirmDialogPanel
            title={m.ocr_recognizing()}
            description={m.ocr_processing_description()}
            confirmText={m.ocr_copy_text()}
            onConfirm={noop}
            isConfirming
          >
            <div className="space-y-2">
              <div className="h-4 w-full animate-pulse rounded bg-surface-strong" />
              <div className="h-4 w-3/4 animate-pulse rounded bg-surface-strong" />
              <div className="h-4 w-5/6 animate-pulse rounded bg-surface-strong" />
            </div>
          </ConfirmDialogPanel>
        </Shot>
        <Shot where="Action bar → Copy text" note="result">
          <ConfirmDialogPanel
            title={m.action_bar_copy_text()}
            description={m.ocr_result_description()}
            confirmText={m.ocr_copy_text()}
            onConfirm={noop}
          >
            <TextArea
              readOnly
              rows={3}
              value={"Press F2 to enter setup\nPress F12 for boot menu"}
            />
          </ConfirmDialogPanel>
        </Shot>
      </Case>
    </>
  );
}
