import { InputLockDialog } from "@components/InputLockDialog";
import { PointerLockBanner, VideoBanners } from "@components/VideoOverlay";

import { Case } from "../../Case";
import { VideoFrame as Screen } from "../../VideoFrame";

const noop = () => undefined;

export default function FullScreenLockLab() {
  return (
    <div className="grid items-start gap-x-6 gap-y-8 lg:grid-cols-2">
      <Case title="First full screen: keyboard and pointer lock" className="">
        <Screen>
          <InputLockDialog show keyboard onLock={noop} onClose={noop} />
        </Screen>
      </Case>

      <Case title="First full screen: pointer lock without keyboard lock" className="">
        <Screen>
          <InputLockDialog show keyboard={false} onLock={noop} onClose={noop} />
        </Screen>
      </Case>

      <Case title="Later full screens: keyboard and pointer lock, banner for 5 s" className="">
        <Screen>
          <VideoBanners>
            <PointerLockBanner show keyboard onLock={noop} />
          </VideoBanners>
        </Screen>
      </Case>

      <Case
        title="Later full screens: pointer lock without keyboard lock, banner for 5 s"
        className=""
      >
        <Screen>
          <VideoBanners>
            <PointerLockBanner show keyboard={false} onLock={noop} />
          </VideoBanners>
        </Screen>
      </Case>
    </div>
  );
}
