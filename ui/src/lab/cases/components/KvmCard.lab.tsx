import KvmCard from "@components/KvmCard";

import { Case } from "../../Case";

const hoursAgo = (hours: number) => new Date(Date.now() - hours * 3_600_000);

export default function KvmCardLab() {
  return (
    <Case title="Device card" className="grid max-w-4xl gap-3 sm:grid-cols-2 lg:grid-cols-3">
      <KvmCard
        title="Server rack"
        id="a1b2c3d4e5f60718"
        online
        lastSeen={new Date()}
        appVersion="0.5.12"
      />
      <KvmCard
        title="Workshop computer"
        id="b2c3d4e5f6071829"
        online={false}
        lastSeen={hoursAgo(5)}
        appVersion="0.5.11"
      />
      <KvmCard title="New device" id="c3d4e5f607182930" online={false} lastSeen={null} />
      <KvmCard
        title="A device with a very long name that does not fit on one line"
        id="d4e5f60718293041"
        online
        lastSeen={new Date()}
      />
    </Case>
  );
}
