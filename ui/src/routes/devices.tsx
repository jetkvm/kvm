import { useState } from "react";
import { Outlet, useLoaderData, useRevalidator, type LoaderFunction } from "react-router";
import { DevicesIcon } from "@phosphor-icons/react/Devices";
import { ArrowRightIcon } from "@phosphor-icons/react/ArrowRight";
import { useInterval } from "usehooks-ts";

import { User } from "@hooks/stores";
import DashboardNavbar from "@components/Header";
import EmptyCard from "@components/EmptyCard";
import KvmCard from "@components/KvmCard";
import { LinkButton } from "@components/Button";
import { checkAuth } from "@/main";
import { CLOUD_API } from "@/ui.config";
import { m } from "@localizations/messages";

export interface CloudDevice {
  id: string;
  name: string;
  online: boolean;
  lastSeen: string;
  version: string;
}

interface LoaderData {
  devices: CloudDevice[] | null;
  user: User;
}
const loader: LoaderFunction = async () => {
  const user = await checkAuth();

  try {
    const res = await fetch(`${CLOUD_API}/devices`, {
      method: "GET",
      credentials: "include",
      mode: "cors",
    });

    if (!res.ok) throw new Error(res.statusText);
    const { devices } = await res.json();
    return { devices, user };
  } catch (e) {
    console.error(e);
    return { devices: null, user };
  }
};

export default function DevicesRoute() {
  const { devices: loaded, user } = useLoaderData() as LoaderData;
  const [devices, setDevices] = useState<CloudDevice[]>(loaded ?? []);
  if (loaded && loaded !== devices) setDevices(loaded);
  const revalidate = useRevalidator();
  useInterval(revalidate.revalidate, 4000);
  return (
    <div className="relative h-full bg-column">
      <div className="grid h-full grid-rows-(--grid-headerBody) select-none">
        <DashboardNavbar
          isLoggedIn={!!user}
          links={[{ title: "Cloud devices", to: "/devices" }]}
          userEmail={user?.email}
          picture={user?.picture}
        />

        <div className="flex h-full overflow-y-auto">
          <div className="mx-auto h-full w-full space-y-6 px-4 sm:max-w-6xl sm:px-8 md:max-w-7xl md:px-12 lg:max-w-8xl">
            <div className="mt-8 flex items-center justify-between border-b border-line pb-4">
              <div>
                <h1 className="text-xl font-semibold text-ink">{m.cloud_kvms()}</h1>
                <p className="text-sm text-ink-muted">{m.cloud_kvms_description()}</p>
              </div>
            </div>

            {devices.length === 0 ? (
              <div className="max-w-3xl">
                <EmptyCard
                  IconElm={DevicesIcon}
                  headline={m.cloud_kvms_no_devices()}
                  description={m.cloud_kvms_no_devices_description()}
                  BtnElm={
                    <LinkButton
                      to="https://jetkvm.com/docs/networking/remote-access"
                      size="SM"
                      theme="primary"
                      TrailingIcon={ArrowRightIcon}
                      text={m.learn_more()}
                    />
                  }
                />
              </div>
            ) : (
              <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
                {devices.map(x => {
                  return (
                    <KvmCard
                      key={x.id}
                      id={x.id}
                      title={x.name ?? x.id}
                      lastSeen={x.lastSeen ? new Date(x.lastSeen) : null}
                      online={x.online}
                      appVersion={x.version}
                    />
                  );
                })}
              </div>
            )}
          </div>
        </div>
      </div>
      <Outlet context={devices} />
    </div>
  );
}

DevicesRoute.loader = loader;
