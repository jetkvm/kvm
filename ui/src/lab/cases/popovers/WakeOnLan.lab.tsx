import WakeOnLanModal from "@components/popovers/WakeOnLan/Index";
import { m } from "@localizations/messages.js";

import { Case, Flow } from "../../Case";
import { click, fill } from "../../play";

export default function WakeOnLanLab() {
  return (
    <Flow>
      <Case title="No devices" scenario="no-wake-devices">
        <WakeOnLanModal />
      </Case>

      <Case
        title="Add a device"
        scenario="no-wake-devices"
        play={async root => {
          await click(root, m.wake_on_lan_empty_add_new_device());
          await fill(root, "input", "Workstation");
        }}
      >
        <WakeOnLanModal />
      </Case>

      <Case title="Devices">
        <WakeOnLanModal />
      </Case>

      <Case
        title="Delete a device"
        play={root => click(root, m.wake_on_lan_device_list_delete_device())}
      >
        <WakeOnLanModal />
      </Case>

      <Case
        title="Wake failed"
        scenario="wake-fails"
        play={root => click(root, m.wake_on_lan_device_list_wake())}
      >
        <WakeOnLanModal />
      </Case>
    </Flow>
  );
}
