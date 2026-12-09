import { Button } from "@components/Button";
import { StatusCard } from "@components/StatusCard";

import { Case } from "../../Case";

export default function StatusCardLab() {
  return (
    <>
      <Case title="Offer" className="block max-w-xl">
        <StatusCard
          state="offer"
          title="OS Services 0.4.6 is available"
          description="Install it on the target computer from here."
        >
          <Button size="SM" theme="primary" text="Install" />
          <Button size="SM" theme="light" text="Later" />
        </StatusCard>
      </Case>
      <Case title="Busy with progress" className="block max-w-xl">
        <StatusCard
          state="busy"
          title="Sending files"
          description={<span className="block truncate">report.pdf — 12 MB / 31 MB</span>}
          progress={39}
        >
          <Button size="SM" theme="light" text="Cancel" />
        </StatusCard>
      </Case>
      <Case title="Busy, no progress" className="block max-w-xl">
        <StatusCard
          state="busy"
          title="Update in progress"
          description="Leave the JetKVM powered on."
        >
          <Button size="SM" theme="light" text="View details" />
        </StatusCard>
      </Case>
      <Case title="Done" className="block max-w-xl">
        <StatusCard
          state="done"
          title="Files sent"
          description="They are in the Downloads folder."
          progress={100}
        >
          <Button size="SM" theme="light" text="Close" />
        </StatusCard>
      </Case>
      <Case title="Failed" className="block max-w-xl">
        <StatusCard
          state="failed"
          title="Update failed"
          description="The target computer did not answer."
        >
          <Button size="SM" theme="primary" text="Retry" />
          <Button size="SM" theme="light" text="Close" />
        </StatusCard>
      </Case>
    </>
  );
}
