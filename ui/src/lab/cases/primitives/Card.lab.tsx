import { HardDriveIcon } from "@phosphor-icons/react/HardDrive";

import { Button } from "@components/Button";
import Card, { Panel, optionTile } from "@components/Card";
import { cx } from "@/cva.config";
import EmptyCard from "@components/EmptyCard";

import { Case } from "../../Case";

export default function CardLab() {
  return (
    <>
      <Case title="Card" className="grid max-w-3xl gap-4 sm:grid-cols-2">
        <Card>
          <div className="p-4 text-sm">A card with plain content.</div>
        </Card>
        <Card className="bg-blue-50 dark:bg-blue-900/30">
          <div className="p-4 text-sm">A card with a class name.</div>
        </Card>
      </Case>

      <Case title="Panel" className="max-w-xl rounded-lg bg-slate-300 p-8 dark:bg-slate-700">
        <Panel>
          <div className="p-6 text-sm">A floating surface for dialogs, popovers and overlays.</div>
        </Panel>
      </Case>

      <Case title="Option tile" className="grid max-w-xl gap-3 sm:grid-cols-2">
        {["Selected", "Not selected"].map((label, index) => (
          <button
            key={label}
            className={cx("px-4 py-3 text-left text-sm", optionTile(index === 0))}
          >
            {label}
          </button>
        ))}
      </Case>

      <Case title="Empty card" className="grid max-w-3xl gap-4 sm:grid-cols-2">
        <EmptyCard headline="No images" description="Upload an image to mount it later" />
        <EmptyCard
          IconElm={HardDriveIcon}
          headline="No images"
          description="Upload an image to mount it later"
          BtnElm={<Button size="SM" theme="primary" text="Upload image" />}
        />
      </Case>
    </>
  );
}
