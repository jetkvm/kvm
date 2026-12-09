import { PlusCircleIcon } from "@phosphor-icons/react/PlusCircle";
import { PlusIcon } from "@phosphor-icons/react/Plus";

import { m } from "@localizations/messages.js";
import { Button } from "@components/Button";

export default function EmptyStateCard({
  onClose,
  setShowAddForm,
}: {
  onClose: () => void;
  setShowAddForm: (show: boolean) => void;
}) {
  return (
    <div className="space-y-4 select-none">
      <div className="flex flex-col items-center gap-y-3 rounded-xl bg-surface px-6 py-8 text-center">
        <PlusCircleIcon className="size-6 text-ink-faint" />
        <div className="space-y-0.5">
          <h3 className="text-[13px] leading-5 font-medium text-ink">
            {m.wake_on_lan_empty_no_devices_added()}
          </h3>
          <p className="text-[12.5px] leading-[18px] text-ink-muted">
            {m.wake_on_lan_empty_add_device_to_start()}
          </p>
        </div>
      </div>
      <div className="flex items-center justify-end gap-x-2">
        <Button size="SM" theme="light" text={m.close()} onClick={onClose} />
        <Button
          size="SM"
          theme="primary"
          text={m.wake_on_lan_empty_add_new_device()}
          onClick={() => setShowAddForm(true)}
          LeadingIcon={PlusIcon}
        />
      </div>
    </div>
  );
}
