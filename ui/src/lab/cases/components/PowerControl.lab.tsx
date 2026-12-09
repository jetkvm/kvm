import { ATXPowerControl } from "@components/extensions/ATXPowerControl";
import { DCPowerControl } from "@components/extensions/DCPowerControl";

import { Case } from "../../Case";

export default function PowerControlLab() {
  return (
    <>
      <Case title="ATX power control" className="max-w-md">
        <ATXPowerControl />
      </Case>

      <Case title="DC power control" className="max-w-md">
        <DCPowerControl />
      </Case>
    </>
  );
}
