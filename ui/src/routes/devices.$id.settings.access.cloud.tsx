import { useCallback, useEffect, useState } from "react";
import { useNavigate } from "react-router";

import { isOnDevice } from "@/main";
import notifications from "@/notifications";
import { cloudAdoptUrl } from "@/utils";
import { Button } from "@components/Button";
import { ExtraCaSection } from "@components/ExtraCaSection";
import { InputFieldWithLabel } from "@components/InputField";
import { LinkCard, LinkCards } from "@components/LinkCard";
import { CloudArt } from "@components/LinkCardArt";
import { Select } from "@components/Select";
import { SettingsItem } from "@components/SettingsItem";
import { SettingsPageHeader } from "@components/SettingsPageheader";
import { SettingsSection } from "@components/SettingsSection";
import { JsonRpcResponse, useJsonRpc } from "@hooks/useJsonRpc";
import { m } from "@localizations/messages.js";

import { CloudState } from "./adopt";

export default function SettingsAccessCloudRoute() {
  const navigate = useNavigate();
  const { send } = useJsonRpc();

  const [isAdopted, setAdopted] = useState(false);
  const [deviceId, setDeviceId] = useState<string | null>(null);
  const [cloudApiUrl, setCloudApiUrl] = useState("");
  const [cloudAppUrl, setCloudAppUrl] = useState("");
  const [selectedProvider, setSelectedProvider] = useState<string>("jetkvm");

  const getCloudState = useCallback(() => {
    send("getCloudState", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return console.error(resp.error);
      const cloudState = resp.result as CloudState;
      setAdopted(cloudState.connected);
      setCloudApiUrl(cloudState.url);

      if (cloudState.appUrl) setCloudAppUrl(cloudState.appUrl);

      const isAPIJetKVMProd = cloudState.url === "https://api.jetkvm.com";
      const isAppJetKVMProd = cloudState.appUrl === "https://app.jetkvm.com";

      if (isAPIJetKVMProd && isAppJetKVMProd) {
        setSelectedProvider("jetkvm");
      } else {
        setSelectedProvider("custom");
      }
    });
  }, [send]);

  const deregisterDevice = () => {
    send("deregisterDevice", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) {
        notifications.error(
          m.access_failed_deregister({
            error: resp.error.data || m.unknown_error(),
          }),
        );
        return;
      }

      getCloudState();
      if (!isOnDevice) navigate("/");
      return;
    });
  };

  const onCloudAdoptClick = useCallback(
    (cloudApiUrl: string, cloudAppUrl: string) => {
      if (!deviceId) {
        notifications.error(m.access_no_device_id());
        return;
      }

      send("setCloudUrl", { apiUrl: cloudApiUrl, appUrl: cloudAppUrl }, (resp: JsonRpcResponse) => {
        if ("error" in resp) {
          notifications.error(
            m.access_failed_update_cloud_url({
              error: resp.error.data || m.unknown_error(),
            }),
          );
          return;
        }

        send("startCloudAdoption", {}, (resp: JsonRpcResponse) => {
          if ("error" in resp) {
            notifications.error(
              m.register_device_error({
                error: resp.error.data || m.unknown_error(),
              }),
            );
            return;
          }

          window.location.href = cloudAdoptUrl(cloudAppUrl, deviceId, resp.result as string);
        });
      });
    },
    [deviceId, send],
  );

  const handleProviderChange = (value: string) => {
    setSelectedProvider(value);

    if (value === "jetkvm") {
      setCloudApiUrl("https://api.jetkvm.com");
      setCloudAppUrl("https://app.jetkvm.com");
    } else {
      if (cloudApiUrl || cloudAppUrl) return;
      setCloudApiUrl("");
      setCloudAppUrl("");
    }
  };

  useEffect(() => {
    getCloudState();

    send("getDeviceID", {}, (resp: JsonRpcResponse) => {
      if ("error" in resp) return console.error(resp.error);
      setDeviceId(resp.result as string);
    });
  }, [send, getCloudState]);

  const securityNote = selectedProvider === "jetkvm" && (
    <>
      {m.access_security_note()}{" "}
      <a
        href="https://jetkvm.com/docs/networking/remote-access"
        target="_blank"
        rel="noopener noreferrer"
        className="font-medium text-accent-ink hover:underline"
      >
        {m.access_learn_security()}
      </a>
    </>
  );

  return (
    <>
      <SettingsPageHeader
        title={m.access_provider_jetkvm()}
        description={m.access_remote_description()}
      />

      {isAdopted ? (
        <SettingsSection footer={securityNote}>
          <SettingsItem
            title={m.access_adopted_message()}
            action={
              <Button
                size="SM"
                theme="lightDanger"
                text={m.access_deregister()}
                onClick={() => {
                  if (deviceId) {
                    if (window.confirm(m.access_confirm_deregister())) {
                      deregisterDevice();
                    }
                  } else {
                    notifications.error(m.access_no_device_id());
                  }
                }}
              />
            }
          />
        </SettingsSection>
      ) : (
        <>
          <LinkCards>
            <LinkCard
              onClick={() => onCloudAdoptClick(cloudApiUrl, cloudAppUrl)}
              title={m.access_adopt_kvm()}
              description={m.access_adopt_description()}
              art={<CloudArt />}
            />
          </LinkCards>

          <SettingsSection footer={securityNote}>
            <SettingsItem
              title={m.access_cloud_provider_title()}
              description={m.access_cloud_provider_description()}
            >
              <Select
                size="SM"
                value={selectedProvider}
                onChange={next => handleProviderChange(next)}
                options={[
                  { value: "jetkvm", label: m.access_provider_jetkvm() },
                  { value: "custom", label: m.access_provider_custom() },
                ]}
              />
            </SettingsItem>

            {selectedProvider === "custom" && (
              <>
                <InputFieldWithLabel
                  size="SM"
                  label={m.access_cloud_api_url_label()}
                  value={cloudApiUrl}
                  onChange={e => setCloudApiUrl(e.target.value)}
                  placeholder="https://api.example.com"
                />
                <InputFieldWithLabel
                  size="SM"
                  label={m.access_cloud_app_url_label()}
                  value={cloudAppUrl}
                  onChange={e => setCloudAppUrl(e.target.value)}
                  placeholder="https://app.example.com"
                />
              </>
            )}
          </SettingsSection>
        </>
      )}

      <ExtraCaSection />
    </>
  );
}
