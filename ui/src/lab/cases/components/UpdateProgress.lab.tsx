import Card from "@components/Card";
import UpdatingStatusCard from "@components/UpdatingStatusCard";

import { Case } from "../../Case";

const parts = [
  {
    label: "System",
    part: { pending: true, status: "Downloading", progress: 12, complete: false },
  },
  { label: "System", part: { pending: true, status: "Verifying", progress: 55, complete: false } },
  { label: "App", part: { pending: true, status: "Installing", progress: 90, complete: false } },
  { label: "App", part: { pending: false, status: "Installed", progress: 100, complete: true } },
];

export default function UpdateProgressLab() {
  return (
    <Case title="Update part" className="max-w-md space-y-4">
      {parts.map(({ label, part }) => (
        <Card key={part.status}>
          <div className="p-4">
            <UpdatingStatusCard label={label} part={part} />
          </div>
        </Card>
      ))}
    </Case>
  );
}
