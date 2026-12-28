import { useLayoutEffect, useState } from "react";

import InfoBar from "@components/InfoBar";
import { useHidStore, useSettingsStore } from "@hooks/stores";

import { Case, Flow } from "../../Case";

const locks = {
  num_lock: false,
  caps_lock: false,
  scroll_lock: false,
  compose: false,
  kana: false,
  shift: false,
};

function Bar({
  troubleshooting = false,
  caps = false,
}: {
  troubleshooting?: boolean;
  caps?: boolean;
}) {
  const [ready, setReady] = useState(false);
  useLayoutEffect(() => {
    useSettingsStore.setState({ debugMode: troubleshooting });
    if (caps) {
      useHidStore.setState({ keyboardLedState: { ...locks, caps_lock: true, num_lock: true } });
    }
    setReady(true);
  }, [troubleshooting, caps]);
  return (
    <div className="w-full overflow-hidden rounded-lg ring-1 ring-line">
      <div className="h-24 bg-column" />
      {ready && <InfoBar />}
    </div>
  );
}

const wide = { className: "", width: 1400 };

export default function InfoBarLab() {
  return (
    <Flow>
      <Case title="Normal" {...wide}>
        <Bar />
      </Case>
      <Case title="Lock keys on" {...wide}>
        <Bar caps />
      </Case>
      <Case title="OS Services" scenario="os-services" {...wide}>
        <Bar />
      </Case>
      <Case title="Troubleshooting" {...wide}>
        <Bar troubleshooting />
      </Case>
      <Case title="Troubleshooting with OS Services" scenario="os-services" {...wide}>
        <Bar troubleshooting />
      </Case>
      <Case title="USB not attached" scenario="usb-not-attached" {...wide}>
        <Bar />
      </Case>
    </Flow>
  );
}
